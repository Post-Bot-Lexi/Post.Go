package session

import "testing"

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
