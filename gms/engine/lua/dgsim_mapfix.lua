-- MAPLUA: the host's fix-ups of MM_Map_v3's own scripts, over their tables after the level's scripts are loaded; the
-- game's data stays as it is (gms/core/matchflow/mapfix.h). gms/engine/mapfix.cpp runs this
-- chunk on the server's lua_State at the level start (and again once a second until everything is in), after its
-- switches: dgsim_mapfix.wanted (false: [host] map_script_fixups=0) for points 1 and 2, and
-- dgsim_mapfix.wardKeepsRecall (false: [host] ward_keeps_recall=0) for point 3, a change on every level. Returns a
-- one-line state.
--   1. modifier_MM_BlueBuff.bonusHasteMod and modifier_MM_OrangeBuff.damageReductionMod name modifiers no script
--      defines (modifier_MM_BlueBuff_BonusHaste, modifier_MM_OrangeBuff_DamageReduction): each request asserted
--      LabsAbilities.cpp 2346 and gave nothing. They are pointed at the SM siblings' GUIDs
--      (modifier_Jungle_BlueBuff_BonusHaste, modifier_Jungle_OrangeBuff_DamageReduction), which the client knows too.
--      Skipped when a script defines the missing name after all, or the sibling isn't loaded.
--   2. modifier_MM_regenSpeed removes "modifier 0" (its Tick, Deactivate, OnDealtDamage; OnTookDamage on kObjIDNone):
--      the project's own functions (written from the script's evident intent, not taken from the game) keep the
--      handle its Activate returned and remove that, once. OnTookDamage removes it too [assumed: the twin of
--      OnDealtDamage; the original passes kObjIDNone, which removes nothing].
--   3. On every level, under its own switch dgsim_mapfix.wardKeepsRecall (false: [host] ward_keeps_recall=0), not a
--      fix but a deliberate change: modifier_returntobase.OnAbilityUsed ends the recall on any ability cast, including
--      a ward placed inside its cast range (requiresAgent = false, so the cast itself doesn't interrupt the recall).
--      ability_Item_Ward and ability_Outlaw_Passive_Ward return true, so a ward in range keeps the recall; every other
--      ability still goes to the script's own handler (false). A ward out of range still ends the recall: the command
--      queue interrupts it when the ward is queued, and the shaper walks.
-- Test: gms/engine/lua/tests/test_dgsim_mapfix.lua (re/scripts/bots_lua_check.py --callers).

dgsim_mapfix = dgsim_mapfix or {}
local M = dgsim_mapfix
M.version = '2'
M.done = M.done or {}

local function global(name)
  if type(_G) == 'table' then return rawget(_G, name) end
  return nil
end

M.redirects = {
  { holder = 'modifier_MM_BlueBuff', field = 'bonusHasteMod', missing = 'modifier_MM_BlueBuff_BonusHaste',
    sibling = 'modifier_Jungle_BlueBuff_BonusHaste' },
  { holder = 'modifier_MM_OrangeBuff', field = 'damageReductionMod', missing = 'modifier_MM_OrangeBuff_DamageReduction',
    sibling = 'modifier_Jungle_OrangeBuff_DamageReduction' },
}

-- One redirect: 'applied', 'kept (defined)', 'waiting' (a table not loaded yet) or 'skipped (...)'.
local function redirect(r)
  local h = global(r.holder)
  if type(h) ~= 'table' then return 'waiting' end
  if type(global(r.missing)) == 'table' then return 'kept (' .. r.missing .. ' is defined)' end
  if type(global(r.sibling)) ~= 'table' then return 'waiting' end
  if not (nUtil and nUtil.SPID) then return 'skipped (no nUtil.SPID)' end
  local want = nUtil.SPID(r.sibling)
  local was = h[r.field]
  if was ~= nUtil.SPID(r.missing) and was ~= want then
    return 'skipped (' .. r.holder .. '.' .. r.field .. ' names something else)'
  end
  h[r.field] = want
  return 'applied'
end

-- The haste's handle: the one Activate kept, removed at most once.
local function removeSpeed(p)
  if p.dgsimSpeedMod ~= nil then
    nAttribute.RemoveAttributeModifier(p.myObjectID, p.dgsimSpeedMod)
    p.dgsimSpeedMod = nil
  end
end

local function fixRegenSpeed(t)
  local F = nAbilityFns
  local activate = t[F.Activate]
  if type(activate) ~= 'function' then return false end
  t[F.Activate] = function(p)
    local r = activate(p)  -- the script's own: p.translatedToken = the MovementSpeedPercentIncrease modifier
    p.dgsimSpeedMod = p.translatedToken
    return r
  end
  t[F.Tick] = function(p)
    nThread.WaitForXSeconds(2, p.snapshot)
    removeSpeed(p)
    p.translatedToken = nAttribute.AttributeInterpolate(p.myObjectID, p.snapshot, nAttributeType.MovementSpeed, 3, 0,
                                                        0.2, 20, nAttributeOp.kPercentChangeBest)
  end
  t[F.Deactivate] = function(p)
    removeSpeed(p)
    if p.effectToDestroy ~= nil then
      nEffect.DestroyEffect(p.myObjectID, false, p.effectToDestroy)
    end
  end
  t[F.OnDealtDamage] = function(p) removeSpeed(p) end
  t[F.OnTookDamage] = function(p) removeSpeed(p) end
  return true
end

-- A ward cast keeps the recall; every other ability goes to the script's own OnAbilityUsed.
local function fixRecallWard(t)
  local F = nAbilityFns
  local onUsed = t[F.OnAbilityUsed]
  if type(onUsed) ~= 'function' then return 'skipped (no OnAbilityUsed)' end
  if not (nUtil and nUtil.SPID) then return 'skipped (no nUtil.SPID)' end
  local ward = nUtil.SPID('ability_Item_Ward')
  local outlawWard = nUtil.SPID('ability_Outlaw_Passive_Ward')
  t[F.OnAbilityUsed] = function(p)
    local a = p and p.abilityUsedAbility
    if a ~= nil and (a == ward or a == outlawWard) then return true end
    return onUsed(p)
  end
  return 'applied'
end

-- MM_Map_v3's fix-ups (points 1 and 2): adds their parts to `parts`, returns how many still wait.
local function applyMm(parts)
  local pending = 0
  for _, r in ipairs(M.redirects) do
    local s = M.done[r.holder]
    if s == nil or s == 'waiting' then
      s = redirect(r)
      M.done[r.holder] = s
    end
    if s == 'waiting' then pending = pending + 1 end
    parts[#parts + 1] = r.holder .. '.' .. r.field .. ' -> ' .. r.sibling .. ': ' .. s
  end
  if not M.done.regenSpeed then
    local t = global('modifier_MM_regenSpeed')
    if type(t) == 'table' and type(nAbilityFns) == 'table' then
      M.done.regenSpeed = fixRegenSpeed(t) and 'applied' or 'skipped (no Activate)'
    end
  end
  if not M.done.regenSpeed then pending = pending + 1 end
  parts[#parts + 1] = 'modifier_MM_regenSpeed handle: ' .. (M.done.regenSpeed or 'waiting')
  return pending
end

-- The ward that keeps a recall (point 3): adds its part, returns 1 while modifier_returntobase isn't loaded.
local function applyRecallWard(parts)
  if not M.done.recallWard then
    local t = global('modifier_returntobase')
    if type(t) == 'table' and type(nAbilityFns) == 'table' then
      M.done.recallWard = fixRecallWard(t)
    end
  end
  parts[#parts + 1] = 'modifier_returntobase ward: ' .. (M.done.recallWard or 'waiting')
  return M.done.recallWard and 0 or 1
end


-- Rezen (PC_Weaver) W (Sever) cast delay & reliable impact SFX/VFX (matches Petrus Q 0.20s / Basko Q 0.25s):
--   Shipped ability_Weaver_W_KnifeTactics defines timeToHit = 0.15 but never waits in Tick, deals damage on tick 0,
--   and spawns hitEffect attached to myTargetID AFTER TakeDamage (dropping VFX + SFX on minion executes and cutting
--   the 360-degree spin off immediately). Add a crisp 0.24s cast wind-up synced to Weaver_w_attack, basicAttackDelay,
--   and world-space impact effect fired BEFORE TakeDamage directly via weaver_default_W_impact_effect.ServerEventDef.
local function fixWeaverW(t)
  local F = nAbilityFns
  if type(F) ~= 'table' or type(t[F.Tick]) ~= 'function' then return 'skipped (no Tick)' end
  t.timeToHit = 0.24
  t.basicAttackDelay = 0.35
  local directFx = nil
  if nUtil and nUtil.GetAsset then
    local ok, fx = pcall(nUtil.GetAsset, 'weaver_default_W_impact_effect.ServerEventDef')
    if ok and fx ~= nil and fx ~= 0 and fx ~= kNullAsset then
      directFx = fx
    end
  end
  t[F.Tick] = function(p)
    if nLocomotion and nLocomotion.TurnToFaceTargetObject then
      nLocomotion.TurnToFaceTargetObject(p.myObjectID, p.myTargetID)
    end
    nGameObject.SetAnimationState(p.myObjectID, t.animationState)
    nThread.WaitForXSeconds(t.timeToHit, p.snapshot)
    if (nGameObject.Exists and not nGameObject.Exists(p.myTargetID)) or not nGameObject.IsAlive(p.myTargetID) then
      if nAbility.ReleaseAgent then nAbility.ReleaseAgent() end
      return false
    end
    if nAbility.ValidateRange and not nAbility.ValidateRange(8.5) then
      if nAbility.ReleaseAgent then nAbility.ReleaseAgent() end
      return false
    end
    local maxHP = nGameObject.GetMaxHitPoints(p.myTargetID)
    local curHP = nGameObject.GetHitPoints(p.myTargetID)
    local hpPct = (maxHP and maxHP > 0) and (curHP / maxHP) or 1.0
    local execMult = math.min(1.0 - (hpPct - t.maxValueAtThisPercent) / (1.0 - t.maxValueAtThisPercent), 1.0)
    if execMult < 0.0 then execMult = 0.0 end
    local power = nAttribute.GetAttributeValue(p.myObjectID, nAttributeType.Power)
    local minDmg = nAbility.GetRankedValue(t.minDamage, p.rank) + power * t.minDamageCoefficient
    local maxDmg = nAbility.GetRankedValue(t.maxDamage, p.rank) + power * t.maxDamageCoefficient
    local dmg = minDmg + (maxDmg - minDmg) * execMult
    local dirToTarget = kZeroVector
    if nGameObject.GetDirectionToTargetPosition then
      local ok, d = pcall(nGameObject.GetDirectionToTargetPosition, p.myObjectID, p.myTargetID)
      if ok and d ~= nil then dirToTarget = d end
    end
    local hitFx = directFx or t.hitEffect
    nEffect.CreateEffect(false, hitFx, p.myTargetID, kZeroVector, dirToTarget, p.myObjectID, p.myTeam, 0.0, kObjIDNone, kZeroVector, 0.0)
    nGameObject.TakeDamage(p.snapshot, p.myTargetID, dmg, 0.0, t.descriptors, kZeroVector)
    if modifier_Weaver_Passive and modifier_Weaver_Passive.OnWDamage then
      modifier_Weaver_Passive.OnWDamage(p.myObjectID, p.snapshot, p.rank, p.myTargetID)
    end
    if nGameObject.IsAlive(p.myTargetID) then
      if not nAbility.PayCooldownAndMana(true, true) then
        return
      end
    else
      nModifier.RequestModifier(p.myObjectID, p.myObjectID, t.speedMod, p.snapshot, p.rank, kZeroVector, nil)
      if modifier_Weaver_Passive and modifier_Weaver_Passive.RefreshShield then
        modifier_Weaver_Passive.RefreshShield(p.myObjectID, p.snapshot, p.rank)
      end
    end
    if nAbility.ReleaseAgent then nAbility.ReleaseAgent() end
  end
  return 'applied'
end

-- Creation (Vital Blessing, +30% HealIncrease) shield scaling safeguard:
--   AA_Balance_Scripts.package overrides nGameObject.InitializeShieldValue on both client and host, and we also
--   reinforce it here on the host lua_State so Linux filesystem package mount order can never shadow it.
local function fixCreationShield()
  if type(nGameObject) ~= 'table' or type(nAttribute) ~= 'table' or type(nAttributeType) ~= 'table' then
    return 'waiting'
  end
  if nAttributeType.HealIncrease == nil or nAttributeType.HealingReduction == nil then
    return 'skipped (missing HealIncrease/HealingReduction)'
  end
  nGameObject.InitializeShieldValue = function(targetObj, baseShield)
    local amt = baseShield or 0.0
    local inc = nAttribute.GetAttributeValue(targetObj, nAttributeType.HealIncrease) or 0.0
    local red = nAttribute.GetAttributeValue(targetObj, nAttributeType.HealingReduction) or 0.0
    return amt * (1.0 + inc) * (1.0 - red)
  end
  return 'applied'
end

-- Vanquish live-damage buff watcher: attaches the hidden match-wide modifier_Item_Vanquish_Watcher
-- (deactivationType = 0) once at level load onto the Mortal Guardian (which exists before shaper select, so long
-- shaper-select timers can never expire mapfix retries), falling back to a player shaper on maps without a Guardian.
local function ensureVanquishWatcher()
  if type(global('modifier_Item_Vanquish_Watcher')) ~= 'table' then
    return 'waiting'
  end
  if type(nModifier) ~= 'table' or type(nAttribute) ~= 'table'
     or type(nUtil) ~= 'table' or type(nGameObject) ~= 'table' then
    return 'waiting'
  end
  local watcherGuid = nUtil.SPID('modifier_Item_Vanquish_Watcher')
  local hostObj = nil
  if type(nBattlegrounds) == 'table' and type(nTeamID) == 'table' and nBattlegrounds.GetGuardianOnTeam then
    for _, tm in ipairs({ nTeamID.Mortal, nTeamID.Spirit }) do
      local g = nBattlegrounds.GetGuardianOnTeam(tm)
      if g ~= nil and g ~= kObjIDNone and (not nGameObject.Exists or nGameObject.Exists(g)) then
        if nModifier.AgentHasModifierMatchingGUID(g, watcherGuid) then
          return 'applied'
        end
        if hostObj == nil and (not nGameObject.IsAlive or nGameObject.IsAlive(g)) then
          hostObj = g
        end
      end
    end
  end
  if hostObj == nil and type(nPlayer) == 'table' and nPlayer.GetPlayerIds then
    local pids = nPlayer.GetPlayerIds()
    if type(pids) == 'table' then
      for _, pid in ipairs(pids) do
        local c = nPlayer.GetPlayerControlledObjectID(pid)
        if c ~= nil and c ~= kObjIDNone and (not nGameObject.Exists or nGameObject.Exists(c)) then
          if nModifier.AgentHasModifierMatchingGUID(c, watcherGuid) then
            return 'applied'
          end
          if hostObj == nil and (not nGameObject.IsAlive or nGameObject.IsAlive(c)) then
            hostObj = c
          end
        end
      end
    end
  end
  if hostObj == nil then
    return 'waiting'
  end
  local snap = nAttribute.CreateAttributeSnapshot_FromObject(hostObj, kObjIDNone)
  nModifier.RequestModifier(hostObj, hostObj, watcherGuid, snap, 1, kZeroVector, nil)
  nAttribute.RemoveAttributeSnapshot(snap)
  return 'waiting'
end

-- Global Parasite death/respawn timer hooks: wraps ability_Parasite_Death Activate/Deactivate so
-- dgsim_parasite_timer tracks exact respawnAt = GetMatchTime() + respawnTime (300s) for both teams
-- regardless of vision, without false-triggering on Stage 1->2 / Stage 2->3 upgrades while alive.
local function fixParasiteTimer(t)
  local F = nAbilityFns
  if type(F) ~= 'table' or type(t[F.Activate]) ~= 'function' or type(t[F.Deactivate]) ~= 'function' then
    return 'skipped (missing Activate/Deactivate)'
  end
  dgsim_parasite_timer = dgsim_parasite_timer or { seen = false, born = false, respawnAt = 0.0, activeDeath = false }
  local origAct = t[F.Activate]
  local origDeact = t[F.Deactivate]
  t[F.Activate] = function(p)
    local st = dgsim_parasite_timer
    if type(st) ~= 'table' then
      st = { seen = false, born = false, respawnAt = 0.0, activeDeath = false }
      dgsim_parasite_timer = st
    end
    local now = (nGameSimulator and nGameSimulator.GetMatchTime and nGameSimulator.GetMatchTime()) or 0.0
    st.seen = true
    st.born = true
    st.activeDeath = true
    st.respawnAt = now + (t.respawnTime or 300.0)
    local r = origAct(p)
    local w = global('modifier_Item_Vanquish_Watcher')
    if type(w) == 'table' and type(w.SyncParasiteTimer) == 'function' then
      pcall(w.SyncParasiteTimer)
    end
    return r
  end
  t[F.Deactivate] = function(p)
    local st = dgsim_parasite_timer
    if type(st) ~= 'table' then
      st = { seen = false, born = false, respawnAt = 0.0, activeDeath = false }
      dgsim_parasite_timer = st
    end
    st.seen = true
    st.born = true
    st.activeDeath = false
    st.respawnAt = 0.0
    local r = origDeact(p)
    local w = global('modifier_Item_Vanquish_Watcher')
    if type(w) == 'table' and type(w.SyncParasiteTimer) == 'function' then
      pcall(w.SyncParasiteTimer)
    end
    return r
  end
  return 'applied'
end

local function installDynamicMusic()
  if type(nAbilityFns) ~= 'table' or not nAbilityFns.Tick then return 'waiting' end
  local F = nAbilityFns
  M.music = M.music or {
    started = false,
    stopped = false,
    lastTick = -10.0,
    hasSmoothed = false,
    smoothedDiff = 0.0,
    kills = { [1] = 0, [2] = 0 },
    wasAlive = {},
    lastCombat = {},
    intensity = {},
    intensityLastChange = {},
    teamState = { [1] = 2, [2] = 2 },       -- 0=Losing, 1=Disadvantage, 2=Neutral, 3=Advantage, 4=Winning
    teamLastChange = { [1] = -100.0, [2] = -100.0 },
    specState = 2,                          -- Spectator |W|: 2=Neutral, 3=Advantage, 4=Winning
    specLastChange = -100.0,
    lastProtoStop = -100.0,
    assets = {},
    hooked = {},
    bindings = nil,
    installTries = 0,
  }
  local st = M.music
  st.installTries = (st.installTries or 0) + 1

  local STATE_DEFS = {
    [0] = 'Music_State_Losing.ClientFeedbackDef',
    [1] = 'Music_State_Disadvantage.ClientFeedbackDef',
    [2] = 'Music_State_Neutral.ClientFeedbackDef',
    [3] = 'Music_State_Advantage.ClientFeedbackDef',
    [4] = 'Music_State_Winning.ClientFeedbackDef',
  }

  -- Only Shaper, Objective (Parasite / Spirit Wells), and Structure (Bindings / Guardian) combat
  -- raises per-player music_intensity to high; lane minions (0..2), jungle camps (3,6,7), and wards (16) stay low.
  local QUALIFYING_NPCS = {
    [8] = true,   -- nNPCType.ObjectiveMajor (Parasite)
    [9] = true,   -- nNPCType.Tower (Binding)
    [10] = true,  -- nNPCType.GoldMine (Spirit Well)
    [11] = true,  -- nNPCType.PlayerPet (Shaper summon/turret)
    [12] = true,  -- nNPCType.Follower (Spirit Well worker)
    [13] = true,  -- nNPCType.Guardian
    [14] = true,  -- nNPCType.Nub (Guardian shield nub)
    [15] = true,  -- nNPCType.Locus (Guardian/core destructible)
  }

  local function recordMusicDamage(me, other, dmg)
    if st.stopped then return end
    local none = kObjIDNone
    if me == nil or me == none or other == nil or other == none or other == me then return end
    if type(dmg) == 'number' and dmg <= 0.0 then return end
    if not (nGameSimulator and nGameSimulator.GetMatchTime and nGameObject and nPlayer) then return end
    local t = nGameSimulator.GetMatchTime()
    if type(t) ~= 'number' or t < 0.2 then return end
    if nPlayer.IsPlayerControlledObject and nPlayer.IsPlayerControlledObject(me) ~= true then return end
    if nGameObject.IsAlive and nGameObject.IsAlive(me) ~= true then return end
    local myTeam = (nGameObject.GetTeam and nGameObject.GetTeam(me)) or 0
    local otherTeam = (nGameObject.GetTeam and nGameObject.GetTeam(other)) or 0
    if myTeam ~= 0 and otherTeam == myTeam then return end

    local qual = false
    local petOwner = nil
    if nPlayer.IsPlayerControlledObject and nPlayer.IsPlayerControlledObject(other) == true then
      qual = true
    else
      if nGameObject.GetOwnerID then
        local okO, own = pcall(nGameObject.GetOwnerID, other)
        if okO and own ~= nil and own ~= none and own ~= me
           and nPlayer.IsPlayerControlledObject and nPlayer.IsPlayerControlledObject(own) == true then
          local oTeam = (nGameObject.GetTeam and nGameObject.GetTeam(own)) or 0
          if myTeam == 0 or oTeam ~= myTeam then
            qual = true
            petOwner = own
          end
        end
      end
      if not qual and nDirector and nDirector.GetParasiteID then
        local okP, para = pcall(nDirector.GetParasiteID)
        if okP and para ~= nil and para ~= none and other == para then
          qual = true
        end
      end
      if not qual and nGameObject.GetNPCType then
        local okN, npc = pcall(nGameObject.GetNPCType, other)
        if okN and npc ~= nil and QUALIFYING_NPCS[npc] then
          qual = true
        end
      end
    end

    if not qual then return end
    if not (nPlayer.IsBot and nPlayer.IsBot(me) == true) then
      st.lastCombat[tostring(me)] = t
    end
    if petOwner ~= nil and not (nPlayer.IsBot and nPlayer.IsBot(petOwner) == true) then
      if not nGameObject.IsAlive or nGameObject.IsAlive(petOwner) == true then
        st.lastCombat[tostring(petOwner)] = t
      end
    end
  end

  M.OnMusicDamage = function(me, other, dmg) pcall(recordMusicDamage, me, other, dmg) end

  local function getAsset(name)
    local a = st.assets[name]
    if a == nil and nUtil and nUtil.GetAsset then
      local ok, res = pcall(nUtil.GetAsset, name)
      if ok and res ~= nil then
        st.assets[name] = res
        a = res
      end
    end
    return a
  end

  local function evalTeamState(adv, cur)
    local h = 0.75
    if cur == 0 then
      if adv > -6.5 + h then
        if adv >= 6.5 then return 4 end
        if adv >= 2.5 then return 3 end
        if adv > -2.5 then return 2 end
        return 1
      end
      return 0
    elseif cur == 1 then
      if adv <= -6.5 - h then return 0 end
      if adv > -2.5 + h then
        if adv >= 6.5 then return 4 end
        if adv >= 2.5 then return 3 end
        return 2
      end
      return 1
    elseif cur == 2 then
      if adv <= -6.5 then return 0 end
      if adv <= -2.5 - h then return 1 end
      if adv >= 6.5 then return 4 end
      if adv >= 2.5 + h then return 3 end
      return 2
    elseif cur == 3 then
      if adv >= 6.5 + h then return 4 end
      if adv < 2.5 - h then
        if adv <= -6.5 then return 0 end
        if adv <= -2.5 then return 1 end
        return 2
      end
      return 3
    elseif cur == 4 then
      if adv < 6.5 - h then
        if adv <= -6.5 then return 0 end
        if adv <= -2.5 then return 1 end
        if adv < 2.5 then return 2 end
        return 3
      end
      return 4
    end
    return 2
  end

  local function discoverBindings()
    if type(st.bindings) == 'table' and #st.bindings > 0 then
      return st.bindings
    end
    if not (nObjectManager and nObjectManager.GetObjectIdByIndex and nGameObject and nGameObject.GetAssetName and nGameObject.GetTeam) then
      return nil
    end
    local list, seen = {}, {}
    for i = 0, 1023 do
      local id = nObjectManager.GetObjectIdByIndex(i)
      if id == nil or id == kObjIDNone then break end
      local k = tostring(id)
      if not seen[k] then
        seen[k] = true
        local okN, aname = pcall(nGameObject.GetAssetName, id)
        if okN and type(aname) == 'string' and string.find(aname, '^Binding_') then
          local okT, tm = pcall(nGameObject.GetTeam, id)
          if okT and (tm == 1 or tm == 2) then
            list[#list + 1] = { id = id, team = tm }
          end
        end
      end
    end
    if #list > 0 then
      st.bindings = list
    end
    return st.bindings
  end

  local function countBindings()
    local list = discoverBindings()
    if type(list) == 'table' and #list > 0 then
      local c1, c2 = 0, 0
      for _, b in ipairs(list) do
        local alive = (not nGameObject.Exists or nGameObject.Exists(b.id))
          and nGameObject.IsAlive and (nGameObject.IsAlive(b.id) == true)
        if alive then
          if b.team == 1 then c1 = c1 + 1
          elseif b.team == 2 then c2 = c2 + 1 end
        end
      end
      return c1, c2
    end
    if nBattlegrounds and nBattlegrounds.GetNumTowers and type(nLaneID) == 'table'
       and nLaneID.Top ~= nil and nLaneID.Bottom ~= nil then
      local ok1, a1 = pcall(nBattlegrounds.GetNumTowers, 1, nLaneID.Top)
      local ok2, b1 = pcall(nBattlegrounds.GetNumTowers, 1, nLaneID.Bottom)
      local ok3, a2 = pcall(nBattlegrounds.GetNumTowers, 2, nLaneID.Top)
      local ok4, b2 = pcall(nBattlegrounds.GetNumTowers, 2, nLaneID.Bottom)
      local t1 = ((ok1 and type(a1) == 'number') and a1 or 0) + ((ok2 and type(b1) == 'number') and b1 or 0)
      local t2 = ((ok3 and type(a2) == 'number') and a2 or 0) + ((ok4 and type(b2) == 'number') and b2 or 0)
      return t1, t2
    end
    return 0, 0
  end

  local function stepMusic()
    if not (nGameSimulator and nGameSimulator.GetMatchTime and nClientFeedback and nPlayer and nGameObject) then return end
    local t = nGameSimulator.GetMatchTime()
    if type(t) ~= 'number' or t < 0.2 then return end
    local none = kObjIDNone

    -- Kick off the interactive suite right after match start (stops placeholder Play_Prototype_Music)
    local aStopProto = getAsset('Music_Stop_Prototype.ClientFeedbackDef')
    if not st.started then
      local aStartDyn = getAsset('Music_Start_Dynamic.ClientFeedbackDef')
      if aStopProto ~= nil and aStartDyn ~= nil and nClientFeedback.SendEventToAllPlayers then
        pcall(nClientFeedback.SendEventToAllPlayers, aStopProto, none, none)
        pcall(nClientFeedback.SendEventToAllPlayers, aStartDyn, none, none)
        st.started = true
        st.lastProtoStop = t
      end
    elseif t <= 45.0 and (t - (st.lastProtoStop or -100.0)) >= 3.0 then
      -- Re-stop prototype music periodically during early load so late-loading clients never layer both tracks
      if aStopProto ~= nil and nClientFeedback.SendEventToAllPlayers then
        pcall(nClientFeedback.SendEventToAllPlayers, aStopProto, none, none)
        st.lastProtoStop = t
      end
    end

    -- Wait until Play_In_Game_Music_Default's built-in 10s Intro -> Neutral transition settles
    if t < 13.5 or st.stopped then return end
    if t - st.lastTick < 0.5 then return end
    st.lastTick = t

    local objs = nPlayer.GetPlayerControlledObjects and nPlayer.GetPlayerControlledObjects() or nil
    -- Pass 1: track shaper deaths for team kill diff before evaluating momentum
    if type(objs) == 'table' then
      for _, obj in ipairs(objs) do
        if obj ~= nil and obj ~= none then
          local key = tostring(obj)
          local alive = (nGameObject.IsAlive and nGameObject.IsAlive(obj) == true) or false
          local team = nGameObject.GetTeam and nGameObject.GetTeam(obj) or 0
          if st.wasAlive[key] == true and not alive then
            if team == 1 then st.kills[2] = st.kills[2] + 1
            elseif team == 2 then st.kills[1] = st.kills[1] + 1 end
            st.lastCombat[key] = nil
          end
          st.wasAlive[key] = alive
        end
      end
    end

    -- Team performance / match momentum (evaluated first so intensity switches respect the transition lockout)
    local t1, t2 = countBindings()
    local m1 = (nBattlegrounds and nBattlegrounds.GetMinesForTeam and nBattlegrounds.GetMinesForTeam(1)) or nil
    local m2 = (nBattlegrounds and nBattlegrounds.GetMinesForTeam and nBattlegrounds.GetMinesForTeam(2)) or nil
    local w1 = type(m1) == 'table' and #m1 or 0
    local w2 = type(m2) == 'table' and #m2 or 0

    local function guardRatio(team)
      if not (nBattlegrounds and nBattlegrounds.GetGuardianOnTeam) then return 1.0 end
      local g = nBattlegrounds.GetGuardianOnTeam(team)
      if g == nil or g == none then return 1.0 end
      local hp = (nGameObject.GetHitPoints and nGameObject.GetHitPoints(g)) or 0
      local mhp = (nGameObject.GetMaxHitPoints and nGameObject.GetMaxHitPoints(g)) or 0
      if mhp > 0 then return hp / mhp end
      return 1.0
    end

    local g1 = guardRatio(1)
    local g2 = guardRatio(2)
    if (g1 <= 0.0 or g2 <= 0.0) and not st.stopped then
      -- Leave Play_In_Game_Music_Default playing so the client GameOverState::OnGameOver hook
      -- transitions cleanly into the composed Victory/Defeat stinger; GameOverState::Exit stops it.
      st.stopped = true
      return
    end

    local kDiff = st.kills[1] - st.kills[2]
    if kDiff > 8 then kDiff = 8 elseif kDiff < -8 then kDiff = -8 end
    local rawDiff = kDiff + (t1 - t2) * 3.0 + (w1 - w2) * 2.0 + (g1 - g2) * 10.0

    if not st.hasSmoothed then
      st.smoothedDiff = rawDiff
      st.hasSmoothed = true
    else
      st.smoothedDiff = 0.75 * st.smoothedDiff + 0.25 * rawDiff
    end

    -- Hold off on match_status shifts for the first 75s, and enforce a 40s minimum cooldown
    -- between in-match state changes so each composed transition segment finishes cleanly.
    if t >= 75.0 then
      for team = 1, 2 do
        local adv = (team == 1) and st.smoothedDiff or -st.smoothedDiff
        local cur = st.teamState[team]
        local nxt = evalTeamState(adv, cur)
        -- Step at most +/-1 tier per transition so Wwise always uses an authored adjacent transition segment
        if nxt > cur + 1 then nxt = cur + 1
        elseif nxt < cur - 1 then nxt = cur - 1 end
        if nxt ~= cur and (t - st.teamLastChange[team] >= 40.0) then
          local a = getAsset(STATE_DEFS[nxt])
          if a ~= nil and nClientFeedback.SendEventToPlayer and type(objs) == 'table' then
            -- Send per-player instead of SendEventToPlayersOnTeam because Dawngate.exe
            -- hardcodes includeSpectators=true for SendEventToPlayersOnTeam, which would leak
            -- both teams' momentum states to spectators.
            for _, obj in ipairs(objs) do
              if obj ~= nil and obj ~= none then
                local isBot = nPlayer.IsBot and (nPlayer.IsBot(obj) == true)
                if not isBot and nGameObject.GetTeam and nGameObject.GetTeam(obj) == team then
                  if aStopProto ~= nil then
                    pcall(nClientFeedback.SendEventToPlayer, obj, aStopProto, none, none)
                  end
                  pcall(nClientFeedback.SendEventToPlayer, obj, a, none, none)
                end
              end
            end
            st.teamState[team] = nxt
            st.teamLastChange[team] = t
          end
        end
      end

      -- Spectator |W| momentum: follow whichever team is further ahead (Neutral / Advantage / Winning).
      local absAdv = math.abs(st.smoothedDiff)
      local sCur = st.specState or 2
      local sNxt = evalTeamState(absAdv, sCur)
      if sNxt > sCur + 1 then sNxt = sCur + 1
      elseif sNxt < sCur - 1 then sNxt = sCur - 1 end
      if sNxt < 2 then sNxt = 2 end
      if sNxt ~= sCur and (t - (st.specLastChange or -100.0) >= 40.0) then
        local sa = getAsset(STATE_DEFS[sNxt])
        if sa ~= nil and nClientFeedback.SendEventToPlayersOnTeam then
          -- Team 7 sets bit 0x80 (matches zero Team 1/2/neutral players); PlayerMaskForTeams
          -- hardcodes includeSpectators=true, so team=7 delivers exclusively to spectators (slots 10..14).
          if aStopProto ~= nil then
            pcall(nClientFeedback.SendEventToPlayersOnTeam, 7, aStopProto, none, none)
          end
          pcall(nClientFeedback.SendEventToPlayersOnTeam, 7, sa, none, none)
          st.specState = sNxt
          st.specLastChange = t
        end
      end
    end

    -- Pass 2: per-player Shaper/objective/structure combat intensity (10s timeout, driven by
    -- modifier_DG_ParasiteTimer OnDealtDamage/OnTookDamage -> M.OnMusicDamage; locked out for 11.0s
    -- after a team momentum transition so NextBar + 8.35s transition segments never overlap).
    if type(objs) == 'table' then
      local aHigh = getAsset('Music_Intensity_High.ClientFeedbackDef')
      local aLow  = getAsset('Music_Intensity_Low.ClientFeedbackDef')
      for _, obj in ipairs(objs) do
        if obj ~= nil and obj ~= none then
          local isBot = nPlayer.IsBot and (nPlayer.IsBot(obj) == true)
          if not isBot then
            local key = tostring(obj)
            local alive = st.wasAlive[key] == true
            local team = nGameObject.GetTeam and nGameObject.GetTeam(obj) or 0
            local desired = (alive and st.lastCombat[key] ~= nil and (t - st.lastCombat[key] <= 10.0)) and 1 or 0
            local lastChg = st.intensityLastChange[key] or -100.0
            local teamBusy = (team == 1 or team == 2) and ((t - (st.teamLastChange[team] or -100.0)) < 11.0)
            local canSwitch = (not teamBusy) and ((desired == 1) or (not alive) or (st.intensity[key] == nil) or ((t - lastChg) >= 4.0))
            if desired ~= st.intensity[key] and canSwitch then
              local a = (desired == 1) and aHigh or aLow
              if a ~= nil and nClientFeedback.SendEventToPlayer then
                if aStopProto ~= nil then
                  pcall(nClientFeedback.SendEventToPlayer, obj, aStopProto, none, none)
                end
                pcall(nClientFeedback.SendEventToPlayer, obj, a, none, none)
                st.intensity[key] = desired
                st.intensityLastChange[key] = t
              end
            end
          end
        end
      end
    end
  end

  M.DynamicMusicTick = function() pcall(stepMusic) end

  local hookedCount = 0
  local mods = {
    'modifier_Binding_Passive',
    'modifier_Role_Gladiator',
    'modifier_Role_Tactician',
    'modifier_Role_Hunter',
    'modifier_Role_Predator',
  }
  for _, name in ipairs(mods) do
    local t = global(name)
    if type(t) == 'table' and type(t[F.Tick]) == 'function' and not st.hooked[name] then
      local origTick = t[F.Tick]
      t[F.Tick] = function(p)
        M.DynamicMusicTick()
        return origTick(p)
      end
      st.hooked[name] = true
    end
    if st.hooked[name] then hookedCount = hookedCount + 1 end
  end

  local W = global('modifier_Item_Vanquish_Watcher')
  if type(W) == 'table' and type(W.SyncParasiteTimer) == 'function' and not st.hooked.VanquishWatcher then
    local origSync = W.SyncParasiteTimer
    W.SyncParasiteTimer = function(...)
      M.DynamicMusicTick()
      return origSync(...)
    end
    st.hooked.VanquishWatcher = true
  end
  if st.hooked.VanquishWatcher then hookedCount = hookedCount + 1 end

  local B = global('dgsim_bots')
  if type(B) == 'table' and type(B.MissionTick) == 'function' and not st.hooked.MissionTick then
    local origMT = B.MissionTick
    B.MissionTick = function(...)
      M.DynamicMusicTick()
      return origMT(...)
    end
    st.hooked.MissionTick = true
  end
  if st.hooked.MissionTick then hookedCount = hookedCount + 1 end

  if st.hooked.VanquishWatcher then
    return 'applied (' .. hookedCount .. ' hooks, watcher)'
  end
  if hookedCount > 0 and st.installTries >= 5 then
    return 'applied (' .. hookedCount .. ' hooks)'
  end
  return 'waiting'
end

local function fixRenzoQ()
  local q = global('ability_Sculptor_Q_EarthStrike')
  if type(q) ~= 'table' or type(nAbilityFns) ~= 'table' or not nAbilityFns.Tick then return 'waiting' end
  if type(q[nAbilityFns.Tick]) ~= 'function' then return 'waiting' end
  q[nAbilityFns.Tick] = function(self)
    nGameObject.SetAnimationState(self.myObjectID, q.animationState)
    nThread.WaitForXSeconds(q.timeToHit, self.snapshot)
    if not nAbility.ValidateRange(q.validationRange) then
      return false
    end
    if self.myTargetID == nil or self.myTargetID == kObjIDNone
       or (nGameObject.IsAlive and not nGameObject.IsAlive(self.myTargetID)) then
      return false
    end
    if not nAbility.PayCooldownAndMana(false, true) then
      return false
    end
    self.hasUltMod = nModifier.AgentHasModifierMatchingGUID(self.myTargetID, q.ultMod)
    self.hasUltMod2 = nModifier.AgentHasModifierMatchingGUID(self.myTargetID, q.ultMod2)
    if self.hasUltMod or self.hasUltMod2 then
      nGameObject.TakeDamage(self.snapshot, self.myTargetID, 1.0, 0.0, q.trueDamage, kZeroVector)
    end
    nMelee.HitTarget(self.myObjectID, self.myTargetID, self.myTeam, self.snapshot,
      nAbility.GetRankedValue(q.damage, self.rank), q.damageCoefficient, q.descriptors,
      kNullAsset, nil, self.rank, true)
    self.myFacing = nGameObject.GetFacing(self.myObjectID)
    nEffect.CreateEffect(false, q.hitEffect, self.myTargetID, kZeroVector, self.myFacing,
      self.myObjectID, self.myTeam, 0.0, kObjIDNone, kZeroVector, 0.0)
    self.isPlayer = nPlayer.IsPlayerControlledObject(self.myTargetID)
    self.hasStones = nModifier.AgentHasModifierMatchingGUID(self.myObjectID, q.maxedMod)
    if self.isPlayer and not self.hasStones then
      self.stonesModID = nModifier.GetFirstModifierByGUID(self.myObjectID, q.stonesMod)
      self.currentStackCount = nModifier.GetStackCount(self.stonesModID)
      if self.currentStackCount < 4.0 then
        nModifier.RequestModifier(self.myObjectID, self.myObjectID, q.stonesMod, self.snapshot, self.rank, kZeroVector, nil)
        nModifier.RequestModifier(self.myObjectID, self.myObjectID, q.stonesMod, self.snapshot, self.rank, kZeroVector, nil)
      else
        nModifier.RequestModifier(self.myObjectID, self.myObjectID, q.stonesMod, self.snapshot, self.rank, kZeroVector, nil)
      end
    elseif not self.hasStones then
      nModifier.RequestModifier(self.myObjectID, self.myObjectID, q.stonesMod, self.snapshot, self.rank, kZeroVector, nil)
    end
    nThread.WaitForXSeconds(q.animLock, self.snapshot)
  end
  return 'applied'
end

-- Fix Kindra (ShadowAssassin) R persistent dash effect leak:
-- When R1 or R2 is interrupted mid-dash, OnInterrupt returns reactivationWindow without destroying
-- self.chargeEffectRemoval (persistent shadow_assassin_R_dash_effect), and SlashTarget_Activate
-- on the next cast overwrote self.chargeEffectRemoval without destroying the previous handle.
-- That orphaned persistent effect then replayed Kindra's ult SFX + VFX every time she emerged
-- from fog of war for the rest of the match.
local function fixKindraR()
  local r = global('ability_ShadowAssassin_R_Multislash')
  local actFn = global('ability_ShadowAssassin_R_Multislash_SlashTarget_Activate')
  if type(r) ~= 'table' or type(nAbilityFns) ~= 'table' or type(actFn) ~= 'function' then
    return 'waiting'
  end
  local cleanupCharge = function(self)
    if self == nil then return end
    if self.charge ~= nil and nCharge and nCharge.ChargeCleanup then
      pcall(nCharge.ChargeCleanup, self.myObjectID, self.charge)
      self.charge = nil
    end
    if self.chargeEffectRemoval ~= nil and nEffect and nEffect.DestroyEffect then
      pcall(nEffect.DestroyEffect, self.myObjectID, false, self.chargeEffectRemoval)
      self.chargeEffectRemoval = nil
    end
  end
  _G['ability_ShadowAssassin_R_Multislash_SlashTarget_Activate'] = function(self, tbl)
    cleanupCharge(self)
    return actFn(self, tbl)
  end
  if nAbilityFns.OnInterrupt and type(r[nAbilityFns.OnInterrupt]) == 'function' then
    local origInt = r[nAbilityFns.OnInterrupt]
    r[nAbilityFns.OnInterrupt] = function(self)
      cleanupCharge(self)
      return origInt(self)
    end
  end
  return 'applied'
end

-- Fix Freia (Survivor) W dash animation stuck on interrupt/cancel:
-- survivor_W_dash and survivor_W_dash_friendly both loop survivor_w_dash_loop.banim indefinitely
-- until ResetAnimationState runs. Tick resets the animation only after WaitForChargeComplete
-- finishes normally, whereas Deactivate destroys self.cEffect and runs ChargeCleanup without
-- calling ResetAnimationState. If W is interrupted mid-dash, self.cEffect is still non-nil
-- when Deactivate runs, so reset her animation state there (leaving normal 4s W2 window
-- expirations untouched since Tick already cleared self.cEffect).
local function fixFreiaW()
  local w = global('ability_Survivor_W_Dash')
  if type(w) ~= 'table' or type(nAbilityFns) ~= 'table' or not nAbilityFns.Deactivate then
    return 'waiting'
  end
  local origDeact = w[nAbilityFns.Deactivate]
  if type(origDeact) ~= 'function' then
    return 'waiting'
  end
  w[nAbilityFns.Deactivate] = function(self)
    local midDash = (self ~= nil and self.cEffect ~= nil)
    local r1, r2, r3 = origDeact(self)
    if midDash and nGameObject and nGameObject.ResetAnimationState then
      pcall(nGameObject.ResetAnimationState, self.myObjectID, false)
    end
    return r1, r2, r3
  end
  return 'applied'
end

local function applyReborn(parts)
  local pending = 0
  if not M.done.weaverW then
    local t = global('ability_Weaver_W_KnifeTactics')
    if type(t) == 'table' and type(nAbilityFns) == 'table' then
      M.done.weaverW = fixWeaverW(t)
    end
  end
  if not M.done.weaverW then pending = pending + 1 end
  parts[#parts + 1] = 'ability_Weaver_W_KnifeTactics cast delay: ' .. (M.done.weaverW or 'waiting')
  if not M.done.renzoQ or M.done.renzoQ == 'waiting' then
    M.done.renzoQ = fixRenzoQ()
  end
  if M.done.renzoQ == 'waiting' then pending = pending + 1 end
  parts[#parts + 1] = 'ability_Sculptor_Q_EarthStrike dead-target guard: ' .. (M.done.renzoQ or 'waiting')
  if not M.done.kindraR or M.done.kindraR == 'waiting' then
    M.done.kindraR = fixKindraR()
  end
  if M.done.kindraR == 'waiting' then pending = pending + 1 end
  parts[#parts + 1] = 'ability_ShadowAssassin_R_Multislash chargeEffect cleanup: ' .. (M.done.kindraR or 'waiting')
  if not M.done.freiaW or M.done.freiaW == 'waiting' then
    M.done.freiaW = fixFreiaW()
  end
  if M.done.freiaW == 'waiting' then pending = pending + 1 end
  parts[#parts + 1] = 'ability_Survivor_W_Dash deactivate anim reset: ' .. (M.done.freiaW or 'waiting')
  if not M.done.creationShield or M.done.creationShield == 'waiting' then
    M.done.creationShield = fixCreationShield()
  end
  if M.done.creationShield == 'waiting' then pending = pending + 1 end
  parts[#parts + 1] = 'nGameObject.InitializeShieldValue Creation scaling: ' .. (M.done.creationShield or 'waiting')
  if not M.done.parasiteTimer then
    local t = global('ability_Parasite_Death')
    if type(t) == 'table' and type(nAbilityFns) == 'table' then
      M.done.parasiteTimer = fixParasiteTimer(t)
    end
  end
  if not M.done.parasiteTimer then pending = pending + 1 end
  parts[#parts + 1] = 'ability_Parasite_Death global timer: ' .. (M.done.parasiteTimer or 'waiting')
  if not M.done.vanquishWatcher or M.done.vanquishWatcher == 'waiting' then
    M.done.vanquishWatcher = ensureVanquishWatcher()
  end
  if M.done.vanquishWatcher == 'waiting' then pending = pending + 1 end
  parts[#parts + 1] = 'modifier_Item_Vanquish_Watcher: ' .. (M.done.vanquishWatcher or 'waiting')
  if not M.done.dynamicMusic or M.done.dynamicMusic == 'waiting' then
    M.done.dynamicMusic = installDynamicMusic()
  end
  if M.done.dynamicMusic == 'waiting' then pending = pending + 1 end
  parts[#parts + 1] = 'dynamicMusic: ' .. (M.done.dynamicMusic or 'waiting')
  return pending
end

-- Applies what isn't applied yet; returns the state line. Each switch is on unless set to false.
function M.Apply()
  local mm, ward = M.wanted ~= false, M.wardKeepsRecall ~= false
  if not mm and not ward then return 'dgsim_mapfix ' .. M.version .. ': fix-ups off' end
  local parts, pending = {}, 0
  if mm then pending = pending + applyMm(parts) else parts[#parts + 1] = 'MM_Map_v3 fix-ups off' end
  if ward then pending = pending + applyRecallWard(parts) else parts[#parts + 1] = 'ward keeps recall off' end
  pending = pending + applyReborn(parts)
  M.pending = pending
  return 'dgsim_mapfix ' .. M.version .. ': ' .. table.concat(parts, '; ') .. (pending > 0 and ' (pending ' .. pending .. ')' or '')
end

return M.Apply()
