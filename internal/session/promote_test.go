package session

import (
	"context"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"strings"
	"testing"
)

func TestPromotionRights(t *testing.T) {
	ch, group := rightsFor(true), rightsFor(false)
	if ch.Anonymous || group.Anonymous || !ch.PostMessages || group.PostMessages || !group.ManageTopics || ch.ManageTopics || !ch.ManageDirectMessages || !group.ManageRanks {
		t.Fatal("chat rights mismatch")
	}
	for _, r := range []bool{true, false} {
		rights := rightsFor(r)
		partial := rights
		partial.AddAdmins = false
		if !covers(rights, rights) || covers(partial, rights) {
			t.Fatal("partial delegation")
		}
	}
}

func TestPromotionRPCOrder(t *testing.T) {
	for _, mode := range []string{"bot", "human", "upgrade", "already", "forbidden", "verification", "limited", "preserve"} {
		t.Run(mode, func(t *testing.T) {
			invited, edited := false, false
			var rights tg.ChatAdminRights
			api := tg.NewClient(telegram.InvokeFunc(func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
				switch req := in.(type) {
				case *tg.ContactsResolveUsernameRequest:
					r := out.(*tg.ContactsResolvedPeer)
					r.Peer = &tg.PeerUser{UserID: 77}
					r.Users = []tg.UserClass{&tg.User{ID: 77, AccessHash: 123, Bot: mode == "bot"}}
				case *tg.ChannelsGetParticipantRequest:
					r := out.(*tg.ChannelsChannelParticipant)
					if _, self := req.Participant.(*tg.InputPeerSelf); self {
						r.Participant = &tg.ChannelParticipantCreator{}
						if mode == "limited" || mode == "preserve" {
							r.Participant = &tg.ChannelParticipantAdmin{AdminRights: tg.ChatAdminRights{AddAdmins: true, InviteUsers: true}}
						}
						if mode == "forbidden" {
							r.Participant = &tg.ChannelParticipantAdmin{}
						}
					} else if edited {
						if mode == "verification" {
							rights.AddAdmins = false
						}
						rank := ""
						if mode == "upgrade" {
							rank = "Editor"
						}
						r.Participant = &tg.ChannelParticipantAdmin{AdminRights: rights, Rank: rank}
					} else if mode == "preserve" {
						r.Participant = &tg.ChannelParticipantAdmin{AdminRights: tg.ChatAdminRights{DeleteMessages: true}}
					} else if mode == "upgrade" {
						r.Participant = &tg.ChannelParticipantAdmin{AdminRights: tg.ChatAdminRights{Anonymous: true}, Rank: "Editor"}
					} else if mode == "already" {
						r.Participant = &tg.ChannelParticipantAdmin{AdminRights: rightsFor(true)}
					} else {
						return tgerr.New(400, "USER_NOT_PARTICIPANT")
					}
				case *tg.ChannelsInviteToChannelRequest:
					if mode == "bot" || edited {
						t.Fatal("unexpected invitation")
					}
					invited = true
				case *tg.ChannelsEditAdminRequest:
					if mode == "human" && !invited || mode == "upgrade" && (req.Rank != "Editor" || !req.AdminRights.Anonymous) {
						t.Fatal("missing invitation or previous rights")
					}
					if mode == "limited" || mode == "preserve" {
						want := tg.ChatAdminRights{AddAdmins: true, InviteUsers: true, DeleteMessages: mode == "preserve"}
						if !covers(want, req.AdminRights) || !covers(req.AdminRights, want) {
							t.Fatal("wrong delegation")
						}
					}
					rights = req.AdminRights
					edited = true
				default:
					t.Fatalf("unexpected RPC %T", req)
				}
				return nil
			}))
			p := Peers{API: api, channels: map[int64]*tg.InputPeerChannel{-1001234567890: {ChannelID: 1234567890, AccessHash: 555}}}
			result, err := p.Promote(t.Context(), -1001234567890, true, "@test_user")
			switch mode {
			case "forbidden", "already":
				if err == nil || edited || invited {
					t.Fatal(err)
				}
			case "verification":
				if err == nil {
					t.Fatal("unverified success")
				}
			default:
				if err != nil || !edited || !strings.Contains(result, "add_admins") {
					t.Fatal(result, err)
				}
			}
		})
	}
}
