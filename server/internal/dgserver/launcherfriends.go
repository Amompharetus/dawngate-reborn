package dgserver

// The launcher's friends list: the account API's GET /api/friends (rebornapi) gets it here. The account API checks the
// player's token, so a player only ever gets their own friends.

import (
	"encoding/json"
	"sync"
	"time"

	"dawngate/server/internal/blaze"
)

const (
	friendsKept    = 5 * time.Second // how long one answer stays the answer
	friendsMemory  = 2000            // players remembered at once
	portraitKept   = 5 * time.Minute // a new portrait shows up in the launcher after at most this
	portraitMemory = 20000
)

type friendsReply struct {
	OK             bool                 `json:"ok"`
	blaze.Portrait                      // the player's own
	Friends        []blaze.FriendStatus `json:"friends"`
}

type friendsSeen struct {
	body     []byte
	answered time.Time
}

// friendsList answers for one player at a time and keeps each answer for friendsKept.
type friendsList struct {
	friends func(userID int64) ([]blaze.FriendStatus, blaze.Portrait, bool)
	now     func() time.Time

	mu   sync.Mutex
	seen map[int64]friendsSeen
}

func (l *friendsList) answer(userID int64) []byte {
	now := l.now()
	l.mu.Lock()
	s, ok := l.seen[userID]
	l.mu.Unlock()
	if ok && now.Sub(s.answered) < friendsKept {
		return s.body
	}
	list, own, ok := l.friends(userID)
	if !ok {
		list = []blaze.FriendStatus{}
	}
	b, _ := json.Marshal(friendsReply{true, own, list})
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.seen) >= friendsMemory {
		clear(l.seen)
	}
	l.seen[userID] = friendsSeen{b, now}
	return b
}

// portraits keeps the players' portraits for portraitKept, so a long friends list doesn't read every friend's account
// for each answer.
type portraits struct {
	of  func(id int64) (blaze.Portrait, bool)
	now func() time.Time

	mu   sync.Mutex
	kept map[int64]keptPortrait
}

type keptPortrait struct {
	p  blaze.Portrait
	at time.Time
}

func (c *portraits) get(id int64) blaze.Portrait {
	now := c.now()
	c.mu.Lock()
	k, ok := c.kept[id]
	c.mu.Unlock()
	if ok && now.Sub(k.at) < portraitKept {
		return k.p
	}
	p, _ := c.of(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.kept) >= portraitMemory {
		clear(c.kept)
	}
	c.kept[id] = keptPortrait{p, now}
	return p
}

// launcherFriends is the friends list of the game server bz, for rebornapi.Config.Friends.
func launcherFriends(bz *blaze.Server) func(userID int64) []byte {
	pics := &portraits{of: bz.PortraitOf, now: time.Now, kept: map[int64]keptPortrait{}}
	l := &friendsList{now: time.Now, seen: map[int64]friendsSeen{},
		friends: func(userID int64) ([]blaze.FriendStatus, blaze.Portrait, bool) {
			list, own, ok := bz.FriendsOf(userID, pics.get)
			if !ok {
				return nil, blaze.Portrait{}, false
			}
			return list, pics.get(own), true
		}}
	return l.answer
}
