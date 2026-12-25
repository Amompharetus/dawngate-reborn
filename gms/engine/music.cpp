// Dynamic in-game Wwise music state evaluator; see music.h.
#include "music.h"

#include <windows.h>

#include <algorithm>
#include <cmath>
#include <cstdint>

#include "bots.h"
#include "commands.h"
#include "game.h"
#include "host/host.h"
#include "log.h"
#include "wells.h"

using namespace game;

namespace music {
namespace {

constexpr int kMaxSeats = 10;
constexpr double kIntroWaitSeconds = 10.5;
constexpr double kCombatHoldSeconds = 8.0;
constexpr double kTeamMinHoldSeconds = 12.0;
constexpr float kHysteresis = 0.75f;

// Wwise Team State axis (Audio_Wwise/In_Game.bnk -> MusicSwitchCntr 0x253dc199).
enum TeamState {
  kLosing = 0,
  kDisadvantage = 1,
  kNeutral = 2,
  kAdvantage = 3,
  kWinning = 4,
};

const char* TeamStateDef(TeamState s) {
  switch (s) {
    case kLosing:       return "Music_State_Losing.ClientFeedbackDef";
    case kDisadvantage: return "Music_State_Disadvantage.ClientFeedbackDef";
    case kNeutral:      return "Music_State_Neutral.ClientFeedbackDef";
    case kAdvantage:    return "Music_State_Advantage.ClientFeedbackDef";
    case kWinning:      return "Music_State_Winning.ClientFeedbackDef";
  }
  return "Music_State_Neutral.ClientFeedbackDef";
}

const char* TeamStateName(TeamState s) {
  switch (s) {
    case kLosing:       return "Losing";
    case kDisadvantage: return "Disadvantage";
    case kNeutral:      return "Neutral";
    case kAdvantage:    return "Advantage";
    case kWinning:      return "Winning";
  }
  return "Neutral";
}

int g_enabled = -1;
unsigned g_exceptions = 0;

double g_lastCombatS[kMaxSeats] = {};
int g_sentIntensity[kMaxSeats] = {-1, -1, -1, -1, -1, -1, -1, -1, -1, -1};  // -1 unknown, 0 low, 1 high

bool g_hasSmoothed = false;
float g_smoothedDiff = 0.f;  // positive = Team 1 ahead, negative = Team 2 ahead
TeamState g_teamState[3] = {kNeutral, kNeutral, kNeutral};
double g_teamLastChangeS[3] = {-100.0, -100.0, -100.0};

DWORD SehNote(EXCEPTION_POINTERS* ep, const char* what) {
  if (++g_exceptions <= 20)
    Log("EXCEPTION in music (%s): code %08lX at %08lX", what, ep->ExceptionRecord->ExceptionCode,
        reinterpret_cast<DWORD>(ep->ExceptionRecord->ExceptionAddress));
  return EXCEPTION_EXECUTE_HANDLER;
}

bool SehReadHitTarget(void* target, bool* isPlayer, int* seat, int* npcType) {
  __try {
    *isPlayer = Field<unsigned char>(target, gobj::kPlayerControlled) != 0;
    *seat = *isPlayer ? static_cast<int>(Field<unsigned char>(target, gobj::kPlayerIndex)) : -1;
    void* n = Field<void*>(target, npc::kOfObject);
    char* nd = n ? Field<char*>(n, noun::kData) : nullptr;
    *npcType = nd ? Field<int>(nd, npc::kType) : -1;
    return true;
  } __except (SehNote(GetExceptionInformation(), "hit target")) {
    return false;
  }
}

struct SeatSnapshot {
  bool present = false;
  int team = 0;
  int kills = 0;
  bool alive = false;
};

bool SehReadSeat(void* sim, int seat, SeatSnapshot* out) {
  __try {
    void* p = GetPlayerByIndex(sim, static_cast<unsigned>(seat));
    if (!p) return false;
    out->present = true;
    out->team = static_cast<int>(Field<unsigned char>(p, player::kTeam));
    out->kills = static_cast<int>(Field<unsigned>(p, player::kKills));
    const std::uint32_t cid = Field<std::uint32_t>(p, player::kCurrentCreature);
    void* obj = cid ? GetObjectById(cid) : nullptr;
    if (obj) {
      void* cd = Field<void*>(obj, gobj::kCombatant);
      const float hp = cd ? Field<float>(cd, combatant::kHitPoints) : 0.f;
      out->alive = hp > 0.f;
    }
    return true;
  } __except (SehNote(GetExceptionInformation(), "seat snapshot")) {
    return false;
  }
}

TeamState EvaluateTeamState(float advantage, TeamState current) {
  // Base thresholds: Losing <= -6.5, Disadvantage <= -2.5, Neutral (-2.5..2.5), Advantage >= 2.5, Winning >= 6.5.
  // Apply hysteresis around the current state's borders so small fluctuations do not oscillate.
  switch (current) {
    case kLosing:
      if (advantage > -6.5f + kHysteresis) {
        if (advantage >= 6.5f) return kWinning;
        if (advantage >= 2.5f) return kAdvantage;
        if (advantage > -2.5f) return kNeutral;
        return kDisadvantage;
      }
      return kLosing;
    case kDisadvantage:
      if (advantage <= -6.5f - kHysteresis) return kLosing;
      if (advantage > -2.5f + kHysteresis) {
        if (advantage >= 6.5f) return kWinning;
        if (advantage >= 2.5f) return kAdvantage;
        return kNeutral;
      }
      return kDisadvantage;
    case kNeutral:
      if (advantage <= -6.5f) return kLosing;
      if (advantage <= -2.5f - kHysteresis) return kDisadvantage;
      if (advantage >= 6.5f) return kWinning;
      if (advantage >= 2.5f + kHysteresis) return kAdvantage;
      return kNeutral;
    case kAdvantage:
      if (advantage >= 6.5f + kHysteresis) return kWinning;
      if (advantage < 2.5f - kHysteresis) {
        if (advantage <= -6.5f) return kLosing;
        if (advantage <= -2.5f) return kDisadvantage;
        return kNeutral;
      }
      return kAdvantage;
    case kWinning:
      if (advantage < 6.5f - kHysteresis) {
        if (advantage <= -6.5f) return kLosing;
        if (advantage <= -2.5f) return kDisadvantage;
        if (advantage < 2.5f) return kNeutral;
        return kAdvantage;
      }
      return kWinning;
  }
  return kNeutral;
}

}  // namespace

bool Enabled() {
  if (g_enabled < 0) {
    g_enabled = HostOptionInt("dynamic_music", 1) != 0 ? 1 : 0;
    Log("music: dynamic in-game music %s ([host] dynamic_music)", g_enabled ? "enabled" : "OFF");
  }
  return g_enabled != 0;
}

void OnHit(void* target, int creditSeat, bool sameTeam, float dealt, double matchSeconds) {
  if (!Enabled() || !target || sameTeam || dealt <= 0.f || matchSeconds <= 0.0) return;

  bool isPlayer = false;
  int victimSeat = -1;
  int npcType = -1;
  if (!SehReadHitTarget(target, &isPlayer, &victimSeat, &npcType)) return;

  const bool attackerIsShaper = (creditSeat >= 0 && creditSeat < kMaxSeats);
  const bool victimIsShaper = (isPlayer && victimSeat >= 0 && victimSeat < kMaxSeats);

  // Shaper-vs-Shaper combat: both attacker and victim enter combat intensity.
  if (attackerIsShaper && victimIsShaper && creditSeat != victimSeat) {
    g_lastCombatS[creditSeat] = matchSeconds;
    g_lastCombatS[victimSeat] = matchSeconds;
    return;
  }

  // Objective combat (Tower/Binding=2, Guardian=3, Parasite=5): attacking shaper enters combat.
  if (attackerIsShaper && (npcType == 2 || npcType == 3 || npcType == 5)) {
    g_lastCombatS[creditSeat] = matchSeconds;
    return;
  }

  // Taking significant non-shaper damage (e.g. Tower, Guardian, Parasite): victim shaper enters combat.
  if (victimIsShaper && !attackerIsShaper && dealt >= 20.f) {
    g_lastCombatS[victimSeat] = matchSeconds;
  }
}

void OnPlayerDied(int victimSeat) {
  if (victimSeat >= 0 && victimSeat < kMaxSeats) {
    g_lastCombatS[victimSeat] = 0.0;
  }
}

void Tick(void* sim, double matchSeconds, int livingTowersTeam1, int livingTowersTeam2,
          float guardianHpRatio1, float guardianHpRatio2) {
  if (!Enabled() || !sim || matchSeconds < kIntroWaitSeconds) return;

  // 1. Read seats: team kills + per-player alive status for combat intensity.
  int kills[3] = {0, 0, 0};
  SeatSnapshot seats[kMaxSeats];
  for (int i = 0; i < kMaxSeats; ++i) {
    if (SehReadSeat(sim, i, &seats[i]) && (seats[i].team == 1 || seats[i].team == 2)) {
      kills[seats[i].team] += seats[i].kills;
    }
  }

  // 2. Per-player combat intensity (Low / High).
  for (int i = 0; i < kMaxSeats; ++i) {
    if (!seats[i].present || bots::IsBotIndex(i)) continue;
    const bool inCombat = seats[i].alive && g_lastCombatS[i] > 0.0 &&
                          (matchSeconds - g_lastCombatS[i] <= kCombatHoldSeconds);
    const int desired = inCombat ? 1 : 0;
    if (desired != g_sentIntensity[i]) {
      const char* def = desired ? "Music_Intensity_High.ClientFeedbackDef"
                                : "Music_Intensity_Low.ClientFeedbackDef";
      if (cmds::SendPlayerText(sim, static_cast<unsigned>(i), def) != 0) {
        g_sentIntensity[i] = desired;
      }
    }
  }

  // 3. Team performance / match momentum (Losing / Disadvantage / Neutral / Advantage / Winning).
  int wellCount[3] = {0, 0, 0};
  wells::View wv[16];
  const int nw = wells::Views(wv, 16);
  for (int i = 0; i < nw; ++i) {
    if (wv[i].owner == 1 || wv[i].owner == 2) ++wellCount[wv[i].owner];
  }

  const float killDiff = std::clamp(static_cast<float>(kills[1] - kills[2]), -8.f, 8.f);
  const float towerDiff = static_cast<float>(livingTowersTeam1 - livingTowersTeam2) * 3.0f;
  const float wellDiff = static_cast<float>(wellCount[1] - wellCount[2]) * 2.0f;
  const float guardDiff = (guardianHpRatio1 - guardianHpRatio2) * 10.0f;
  const float rawDiff = killDiff + towerDiff + wellDiff + guardDiff;

  if (!g_hasSmoothed) {
    g_smoothedDiff = rawDiff;
    g_hasSmoothed = true;
  } else {
    g_smoothedDiff = 0.75f * g_smoothedDiff + 0.25f * rawDiff;
  }

  for (int team = 1; team <= 2; ++team) {
    const float adv = (team == 1) ? g_smoothedDiff : -g_smoothedDiff;
    const TeamState next = EvaluateTeamState(adv, g_teamState[team]);
    if (next != g_teamState[team] && (matchSeconds - g_teamLastChangeS[team] >= kTeamMinHoldSeconds)) {
      if (cmds::SendFeedback(sim, TeamStateDef(next), 0, 1u << team, 0) != 0) {
        Log("music: team %d state %s -> %s at match %.0f s (adv=%.2f, kills=%d-%d, towers=%d-%d, wells=%d-%d, guard=%.0f%%-%.0f%%)",
            team, TeamStateName(g_teamState[team]), TeamStateName(next), matchSeconds, adv,
            kills[1], kills[2], livingTowersTeam1, livingTowersTeam2, wellCount[1], wellCount[2],
            guardianHpRatio1 * 100.f, guardianHpRatio2 * 100.f);
        g_teamState[team] = next;
        g_teamLastChangeS[team] = matchSeconds;
      }
    }
  }
}

}  // namespace music
