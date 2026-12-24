package dgserver

import (
	"testing"
	"time"

	"dawngate/server/internal/blaze"
)

func TestLauncherFriends(t *testing.T) {
	now, asked := time.Unix(1000, 0), 0
	l := &friendsList{seen: map[int64]friendsSeen{}, now: func() time.Time { return now },
		friends: func(userID int64) ([]blaze.FriendStatus, blaze.Portrait, bool) {
			asked++
			if userID != 5 {
				return nil, blaze.Portrait{}, false
			}
			return []blaze.FriendStatus{{Name: "A", State: "playing", Kind: "PvP match", Secs: 60, Shaper: "Kensu",
				Portrait: blaze.Portrait{Avatar: 7, AvatarItem: "YearZero"}}}, blaze.Portrait{Avatar: 9}, true
		}}
	want := `{"ok":true,"avatar":9,"friends":[{"name":"A","state":"playing","kind":"PvP match","secs":60,"shaper":"Kensu","avatar":7,"avatarItem":"YearZero"}]}`
	for range 3 { // one answer for all three
		if b := string(l.answer(5)); b != want {
			t.Fatal(b)
		}
	}
	if b := string(l.answer(6)); b != `{"ok":true,"avatar":0,"friends":[]}` {
		t.Errorf("an unknown account: %s", b)
	}
	now = now.Add(friendsKept)
	l.answer(5)
	if asked != 3 {
		t.Errorf("asked %d times", asked)
	}
}

func TestPortraitsAreKept(t *testing.T) {
	now, asked := time.Unix(1000, 0), 0
	c := &portraits{now: func() time.Time { return now }, kept: map[int64]keptPortrait{},
		of: func(id int64) (blaze.Portrait, bool) { asked++; return blaze.Portrait{Avatar: uint32(id)}, true }}
	for range 3 {
		if p := c.get(5); p.Avatar != 5 {
			t.Fatal(p)
		}
	}
	now = now.Add(portraitKept)
	c.get(5)
	if asked != 2 {
		t.Errorf("asked %d times", asked)
	}
}
