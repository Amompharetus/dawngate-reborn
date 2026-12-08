// Dynamic in-game Wwise music state evaluator for the match host.
// Drives the shipped Play_In_Game_Music_Default suite's two state axes:
//   - Team performance (Losing / Disadvantage / Neutral / Advantage / Winning) per team
//   - Individual combat intensity (Low / High) per human player
// Controlled by [host] dynamic_music (1 = on, 0 = off).
#pragma once

namespace music {

bool Enabled();

// Called from damage.cpp after an effective hit is applied on the server simulator.
void OnHit(void* target, int creditSeat, bool sameTeam, float dealt, double matchSeconds);

// Called from death.cpp when a player-controlled shaper dies.
void OnPlayerDied(int victimSeat);

// Called once per match second from match.cpp while the match is running.
void Tick(void* sim, double matchSeconds, int livingTowersTeam1, int livingTowersTeam2,
          float guardianHpRatio1, float guardianHpRatio2);

}  // namespace music
