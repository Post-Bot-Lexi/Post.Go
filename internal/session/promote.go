package session

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func (p *Peers) ResolveAccount(ctx context.Context, name string) (*tg.InputPeerUser, error) {
	r, e := p.API.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: strings.TrimPrefix(name, "@")})
	if e != nil {
		return nil, e
	}
	if peer, ok := r.Peer.(*tg.PeerUser); ok {
		for _, obj := range r.Users {
			if user, ok := obj.(*tg.User); ok && !user.Deleted && !user.Self && peer.UserID == user.ID && user.AccessHash != 0 {
				if p.bots == nil {
					p.bots = map[int64]bool{}
				}
				p.bots[user.ID] = user.Bot
				return &tg.InputPeerUser{UserID: user.ID, AccessHash: user.AccessHash}, nil
			}
		}
	}
	return nil, errors.New("account unavailable")
}

var ErrTargetOwner = errors.New("owner cannot be promoted")
var ErrAlreadyAdmin = errors.New("already an administrator with all requested rights")

func rightsFor(channel bool) tg.ChatAdminRights {
	return tg.ChatAdminRights{ChangeInfo: true, PostMessages: channel, EditMessages: channel, DeleteMessages: true, BanUsers: true, InviteUsers: true, PinMessages: !channel, AddAdmins: true, ManageCall: true, Other: true, ManageTopics: !channel, PostStories: channel, EditStories: channel, DeleteStories: channel, ManageDirectMessages: channel, ManageWelcomeMessages: true, ManageRanks: !channel}
}
func permissionNames(r tg.ChatAdminRights) []string {
	var names []string
	for name, enabled := range map[string]bool{
		"change_info":             r.ChangeInfo,
		"post_messages":           r.PostMessages,
		"edit_messages":           r.EditMessages,
		"delete_messages":         r.DeleteMessages,
		"ban_users":               r.BanUsers,
		"invite_users":            r.InviteUsers,
		"pin_messages":            r.PinMessages,
		"add_admins":              r.AddAdmins,
		"anonymous":               r.Anonymous,
		"manage_call":             r.ManageCall,
		"other":                   r.Other,
		"manage_topics":           r.ManageTopics,
		"post_stories":            r.PostStories,
		"edit_stories":            r.EditStories,
		"delete_stories":          r.DeleteStories,
		"manage_direct_messages":  r.ManageDirectMessages,
		"manage_welcome_messages": r.ManageWelcomeMessages,
		"manage_ranks":            r.ManageRanks,
		"manage_linked_peers":     r.ManageLinkedPeers,
	} {
		if enabled {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
func covers(a, b tg.ChatAdminRights) bool {
	have := permissionNames(a)
	for _, key := range permissionNames(b) {
		if !slices.Contains(have, key) {
			return false
		}
	}
	return true
}

// Only the verified MTProto session may delegate rights.
func (p *Peers) Promote(ctx context.Context, chat int64, channel bool, name string) (string, error) {
	ref, e := p.Channel(ctx, chat)
	if e != nil {
		return "", e
	}
	peer, ok := ref.(*tg.InputPeerChannel)
	if !ok {
		return "", errors.New("channel or supergroup required")
	}
	dest := &tg.InputChannel{ChannelID: peer.ChannelID, AccessHash: peer.AccessHash}
	get := func(who tg.InputPeerClass) (tg.ChannelParticipantClass, error) {
		result, e := p.API.ChannelsGetParticipant(ctx, &tg.ChannelsGetParticipantRequest{Channel: dest, Participant: who})
		if e != nil {
			return nil, e
		}
		for _, c := range result.Chats {
			if ch, ok := c.(*tg.Channel); ok && ch.ID == peer.ChannelID && ch.Broadcast != channel {
				return nil, errors.New("chat type changed")
			}
		}
		return result.Participant, nil
	}
	actor, e := get(&tg.InputPeerSelf{})
	if e != nil {
		return "", e
	}
	required := rightsFor(channel)
	switch current := actor.(type) {
	case *tg.ChannelParticipantCreator:
	case *tg.ChannelParticipantAdmin:
		required.Anonymous = current.AdminRights.Anonymous
		if !current.AdminRights.ManageRanks {
			required.ManageRanks = false
		}
		if !covers(current.AdminRights, required) {
			return "", errors.New("insufficient delegation rights")
		}
	default:
		return "", errors.New("administrator required")
	}
	user, e := p.ResolveAccount(ctx, name)
	if e != nil {
		return "", e
	}
	existing, e := get(user)
	if e != nil && !tgerr.Is(e, "USER_NOT_PARTICIPANT") {
		return "", e
	}
	if tgerr.Is(e, "USER_NOT_PARTICIPANT") && !p.bots[user.UserID] {
		_, err := p.API.ChannelsInviteToChannel(ctx, &tg.ChannelsInviteToChannelRequest{Channel: dest, Users: []tg.InputUserClass{&tg.InputUser{UserID: user.UserID, AccessHash: user.AccessHash}}})
		if err != nil && !tgerr.Is(err, "USER_ALREADY_PARTICIPANT") {
			return "", err
		}
	}
	rank := ""
	switch value := existing.(type) {
	case *tg.ChannelParticipantCreator:
		return "", ErrTargetOwner
	case *tg.ChannelParticipantAdmin:
		if covers(value.AdminRights, required) {
			return "", ErrAlreadyAdmin
		}
		rank = value.Rank
		required.Anonymous = required.Anonymous || value.AdminRights.Anonymous
		required.ManageLinkedPeers = value.AdminRights.ManageLinkedPeers
		required.ManageRanks = required.ManageRanks || value.AdminRights.ManageRanks
		if !covers(required, value.AdminRights) {
			return "", errors.New("cannot preserve current privileges")
		}
	}
	_, e = p.API.ChannelsEditAdmin(ctx, &tg.ChannelsEditAdminRequest{Channel: dest, UserID: &tg.InputUser{UserID: user.UserID, AccessHash: user.AccessHash}, AdminRights: required, Rank: rank})
	if e != nil {
		return "", e
	}
	after, e := get(user)
	if e != nil {
		return "", e
	}
	admin, ok := after.(*tg.ChannelParticipantAdmin)
	if !ok || !covers(admin.AdminRights, required) || admin.Rank != rank {
		return "", errors.New("unconfirmed promotion")
	}
	return strings.Join(permissionNames(required), ", "), nil
}
