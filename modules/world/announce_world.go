package world

import (
	"context"

	"github.com/goscape/goscape-services/pkg/friendspb"
)

// announceWorld tells the friends service that this world is there, and who is
// in it. A friends service that was restarted knows of nobody, and a world that
// crashed has left its players behind there; the list puts both right.
//
// The tick makes the list, and it goes out in the same queue as the logins,
// logouts and chat modes: each of them is either in the list or comes after it.
//
// goscape extension: TS's world_connect has no list, so that after a restart
// everybody is offline to their friends until they log in again.
func (s *Server) announceWorld(failed func(error)) {
	s.enqueueRelayAction(func() {
		players := make([]*friendspb.OnlinePlayer, 0, s.getTotalPlayers())
		for p := range s.players.all() {
			if p.username == "" {
				continue
			}
			players = append(players, &friendspb.OnlinePlayer{
				Username37:  p.username37,
				PrivateChat: int32(p.privateChat),
				StaffLvl:    p.staffModLevel,
			})
		}
		s.friendsMutationDispatcher.enqueue(func(ctx context.Context) {
			if err := s.friendsClient.WorldConnect(ctx, int32(s.cfg.NodeID), s.cfg.NodeProfile, players); err != nil {
				failed(err)
			}
		})
	})
}
