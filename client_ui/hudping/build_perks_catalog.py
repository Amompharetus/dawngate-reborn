#!/usr/bin/env python3
"""
Generate UI/Scaleform/Channel/dgperks.json for ShaperSelectLoadout.as.

Reads exact Spiritstone & Spark definitions from:
  - AssetData.snap + zzz_ItemBalance.snap (.PerkShape.bin, .Shape.bin, .Gem.bin)
  - content_rezen.json (active catalogIDs, titles, maxOwnable, attributes, modifiers)
  - Locale.package (0x0654798c PerkModifiers) + ServerData.package Lua tooltip resolution

Verifies every DDS path exists in UI_Icons.snap or zzz_ItemBalance.snap and every
passive description has zero unresolved ~tokens~.
"""

import html as html_mod
from pathlib import Path
import json
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
SRC_ROOT = os.path.dirname(os.path.dirname(HERE))
PROJECT_ROOT = os.path.dirname(SRC_ROOT)
OFFLINE_DIR = os.path.join(PROJECT_ROOT, "Dawngate Offline")
CLIENT_DATA = os.path.join(OFFLINE_DIR, "Dawngate-Data", "client", "Dawngate", "game", "Data")
CONTENT_PATH = os.path.join(OFFLINE_DIR, "Dawngate-Data", "data", "content_rezen.json")
OUT_JSON = os.path.join(HERE, "dgperks.json")

for _p in (
    os.path.join(PROJECT_ROOT, "OpenDawngateServer", "re", "scripts"),
    os.path.join(SRC_ROOT, "website"),
):
    if _p not in sys.path:
        sys.path.insert(0, _p)

import assetdata  # noqa: E402
import dbpf  # noqa: E402
import lua_tooltips  # noqa: E402
import snap  # noqa: E402

# 4 diagonal quadrant test points inside a unit square [cx,cx+1] x [cy,cy+1]:
#   bit 0 (1): Top, bit 1 (2): Right, bit 2 (4): Bottom, bit 3 (8): Left
SUB_PTS = [(0.5, 0.2), (0.8, 0.5), (0.5, 0.8), (0.2, 0.5)]

SOCK_CODE = {
    "Offense.Socket": "g",
    "Defense.Socket": "r",
    "Utility.Socket": "b",
    "Combo.Socket": "a",
}

# Attribute enum -> display label, Dawngate hex color, whether Add op is already a fraction (0..1 -> %)
ATTR_DISPLAY = {
    "Power": ("Power", "#55FF55", False),
    "Mastery": ("Mastery", "#55FF55", False),
    "MaxHealth": ("Health", "#FF5555", False),
    "HealthRegen": ("Health Regeneration", "#FF5555", False),
    "Haste": ("Haste", "#5555FF", False),
    "PhysicalDamageReduction": ("Armor", "#FF5555", False),
    "MagicalDamageReduction": ("Magic Resistance", "#FF5555", False),
    "DefensePenetration": ("Defense Penetration", "#55FF55", False),
    "AbilityCooldownReduction": ("Cooldown Reduction", "#5555FF", True),
    "LifeDrain": ("Lifedrain", "#55FF55", True),
    "NonCombatSpeed": ("Movement Speed", "#5555FF", False),
    "MovementSpeedPercentIncrease": ("Movement Speed", "#5555FF", True),
    "VimPer5": ("Vim per 5s", "#FFFF55", False),
    "ExperiencePercentIncrease": ("Experience Gain", "#5555FF", True),
}

# Canonical AssetData attribute enum (matches server/internal/content/content.go)
ATTRIBUTE_NAMES = [
    "Power", "Mastery", "MaxHealth", "MaxResourcePoints", "HealthRegen", "ResourcePointRegen",
    "ResourcePointPercentRegen", "DisableResourcePointRegen", "NonCombatSpeed", "MovementSpeedFlatDecrease",
    "MovementSpeedCap", "MovementSpeedPercentIncrease", "MovementSpeedPercentDecrease", "SlowEffectivenessReduction",
    "AttackSpeedDecrease", "AttackSpeedIncrease", "Haste", "SpellCooldownReduction", "AbilityCooldownReduction",
    "BasicRangeScale", "AbilityRangeScale", "DamageReduction", "BasicReduction", "AbilityReduction",
    "PhysicalDamageReduction", "MagicalDamageReduction", "ArmorReductionFlatDecrease", "ArmorReductionPercentDecrease",
    "MagicResistReductionFlatDecrease", "MagicResistReductionPercentDecrease", "DefensePenetration",
    "PercentDefensePenetration", "PercentBonusDefensePenetration", "PercentDamageDebuff", "PercentCriticalStrikeDamage",
    "FlatCriticalStrikeDamage", "PercentSpellOverloadDamage", "FlatSpellOverloadDamage", "MaxHealthIncrease",
    "HealingReduction", "HealIncrease", "Silence", "AutoAttackSilence", "Immobilized", "ImmobilizedNoRotate",
    "Unit Pass Through", "Immune", "StealthDetection", "Untargetable", "Unattackable", "Suppressed",
    "HighMobilityDisabled", "AutoAttackDisabled", "CrowdControlDurationDecrease", "ImmuneToDebuffs",
    "ImmuneToKnockback", "ImmuneToStunned", "ImmuneToFear", "ImmuneToSilence", "ImmuneToRooted", "ImmuneToSlow",
    "ImmuneToSuppression", "BehindDirectDamageIncrease", "AoeResistance", "LifeDrain", "BuffDuration", "BodyScale",
    "StructureDamageDeltIncrease", "StructureDamageTakenReduction", "VimPer5", "ExperiencePercentIncrease",
    "HideHealthBar",
]
OP_NAMES = ["NoOp", "Add", "PercentChange", "Clamp", "AddBest", "PercentChangeBest", "MultiplyAdd", "DiminishingReturns"]


def pt_in_poly(x: float, y: float, pts: list[tuple[float, float]]) -> bool:
    inside = False
    n = len(pts)
    j = n - 1
    for i in range(n):
        xi, yi = pts[i]
        xj, yj = pts[j]
        if ((yi > y) != (yj > y)) and (x < (xj - xi) * (y - yi) / (yj - yi) + xi):
            inside = not inside
        j = i
    return inside


def poly_area(pts: list[tuple[float, float]]) -> float:
    a = 0.0
    n = len(pts)
    for i in range(n):
        x1, y1 = pts[i]
        x2, y2 = pts[(i + 1) % n]
        a += x1 * y2 - x2 * y1
    return abs(a) * 0.5


def decompose_shape(polys: list[list[tuple[float, float]]]) -> list[list[int]]:
    exact_area = sum(poly_area(pts) for pts in polys)
    cells = []
    q_count = 0
    for cy in range(4):
        for cx in range(4):
            mask = 0
            for bi, (dx, dy) in enumerate(SUB_PTS):
                if any(pt_in_poly(cx + dx, cy + dy, pts) for pts in polys):
                    mask |= 1 << bi
                    q_count += 1
            if mask:
                cells.append([cx, cy, mask])
    assert abs(exact_area - q_count * 0.25) < 1e-4, f"Area mismatch: {exact_area} vs {q_count * 0.25}"
    return cells


def norm_dds(path: str) -> str:
    return path.replace("\\", "/")


def strip_html(s: str) -> str:
    s = re.sub(r"<br\s*/?>", " ", s, flags=re.I)
    s = re.sub(r"<[^>]+>", "", s)
    s = html_mod.unescape(s)
    return re.sub(r"\s+", " ", s).strip()


# Exact official loadout-screen passive description keys from Locale.package (0x0654798c)
LOADOUT_MOD_KEYS = {
    "modifier_MediumPerk_BloodiedEnemyMovementSpeed": ("Scavenger", "0x109b7b48"),
    "modifier_MediumPerk_DefensePerNearbyEnemy": ("Brawler", "0x109b7e1f"),
    "modifier_MediumPerk_FightPowerRamp": ("Ravager", "0x109b7f1d"),
    "modifier_MediumPerk_BushSpeed": ("Adventurer", "0x109b7fe9"),
    "modifier_MediumPerk_ArmorToPower": ("Hoplite", "0x109b8041"),
    "modifier_MediumPerk_SpeedWhenNotDamaging": ("Outrider", "0x109b808d"),
    "modifier_MediumPerk_DamageReductionOnDamage": ("Berserker", "0x109b817c"),
    "modifier_MediumPerk_BonusPowerOnKill": ("Reaper", "0x109b8525"),
    "modifier_LargePerk_OutOfCombatShieldHandler": ("Warden", "0x109b85e3"),
    "modifier_LargePerk_MagicDamageOnSequentialHits": ("Duelist", "0x109b877f"),
    "modifier_LargePerk_SneakAttack": ("Rogue", "0x109b87e7"),
    "modifier_PerkHandler_AttackSpeedAgainstSameTarget": ("Marauder", "0x1122fb7c"),
    "modifier_PerkHandler_AttackDamageUpSpeedDown": ("Colossus", "0x1124b2f6"),
    "modifier_PerkHandler_ShieldFromBurstDamage": ("Spellweaver", "0x112600bb"),
    "modifier_PerkHandler_PiercingAttacks": ("Piledriver", "0x1165fb2c"),
    "modifier_PerkHandler_TemporaryCooldownReduction": ("Savant", "0x116e5e4b"),
    "modifier_PerkHandler_ProtectDistantAllies": ("Vanguard", "0x116f8a79"),
}


def load_perk_passive_descriptions() -> dict[str, tuple[str, str]]:
    """Return modifier_name -> (passive_title, clean_resolved_description)."""
    loc = dbpf.Package(os.path.join(CLIENT_DATA, "Locale", "en-us", "Locale.package"))
    by_inst = {e.instance: e for e in loc.entries if (e.type, e.group) == (0x02FAC0B6, 0x02FABF01)}
    perk_txt = loc.read(by_inst[0x0654798C]).decode("utf-8", "replace")
    loc_map: dict[str, str] = {}
    for ln in perk_txt.splitlines():
        m = re.match(r"^(0x[0-9a-fA-F]{8})\s+(.*)$", ln.strip())
        if m:
            loc_map[m.group(1).lower()] = m.group(2)

    lua_tables, lua_protos = lua_tooltips.load_all_lua_data(Path(CLIENT_DATA))
    out: dict[str, tuple[str, str]] = {}

    for mod_name, (title, desc_key) in LOADOUT_MOD_KEYS.items():
        raw_desc = loc_map[desc_key.lower()]
        resolved_html, unres = lua_tooltips.resolve_tooltip_html(raw_desc, mod_name, lua_tables, lua_protos)
        assert unres == 0, f"Unresolved tokens ({unres}) in {mod_name}: {resolved_html}"
        clean = strip_html(resolved_html)
        if clean.startswith(title + ":"):
            clean = clean[len(title) + 1 :].strip()
        out[mod_name] = (title, clean)
    return out


def build_catalog() -> dict:
    ad = snap.Snap(os.path.join(CLIENT_DATA, "AssetData.snap"))
    zs = snap.Snap(os.path.join(CLIENT_DATA, "zzz_ItemBalance.snap"))
    ui = snap.Snap(os.path.join(CLIENT_DATA, "UI_Icons.snap"))

    ad_map = {e.name.lower(): (ad, e) for e in ad.entries}
    for e in zs.entries:
        ad_map[e.name.lower()] = (zs, e)

    dds_set = {e.name.lower() for e in ui.entries} | {e.name.lower() for e in zs.entries}

    types, enums = assetdata.load_types(assetdata.DEFAULT_TYPES)
    shape_t = types["shape"]
    ps_t = types["perkshape"]
    gem_t = types["gem"]

    # Attribute and Op enum index maps (matching server/internal/content/content.go)
    attr_enum_map = {n.lower(): i for i, n in enumerate(ATTRIBUTE_NAMES)}
    op_enum_map = {n.lower(): i for i, n in enumerate(OP_NAMES)}

    # Load all .Shape.bin
    shape_geoms: dict[str, dict] = {}
    for name, (src, ent) in ad_map.items():
        if not name.endswith(".shape.bin"):
            continue
        r = assetdata.Reader(src.read(ent), types, enums)
        r.take(shape_t.size)
        obj = r.struct(shape_t, 0)
        polys = [[(float(p[0]), float(p[1])) for p in part["point"]] for part in obj["convexShape"]]
        key = os.path.basename(name)[:-len(".bin")].lower()
        shape_geoms[key] = {
            "tex": norm_dds(obj["texture"]),
            "cells": decompose_shape(polys),
        }

    content = json.load(open(CONTENT_PATH, "r", encoding="utf-8"))
    active_items = {it["catalogID"]: it for it in content["items"] if it.get("type") in ("perk", "gem")}
    perk_by_id = {p["catalogID"]: p for p in content["perks"] if "catalogID" in p}
    passive_descs = load_perk_passive_descriptions()

    shapes_out = []
    gems_out = []
    used_attrs = set()

    for cid, it in sorted(active_items.items()):
        p = perk_by_id.get(cid)
        if not p:
            continue
        asset_name = it.get("asset", "")
        if p["kind"] == "shape":
            bin_key = f"assetdata/binary/{asset_name}.bin".lower()
            src, ent = ad_map[bin_key]
            r = assetdata.Reader(src.read(ent), types, enums)
            r.take(ps_t.size)
            ps_obj = r.struct(ps_t, 0)

            geom_key = ps_obj["shape"].lower()
            geom = shape_geoms[geom_key]
            tex = geom["tex"]
            icon = norm_dds(ps_obj["inventoryIcon"])
            assert tex.lower() in dds_set, f"Missing shape tex DDS: {tex}"
            assert icon.lower() in dds_set, f"Missing shape icon DDS: {icon}"

            socks = []
            for sk in ps_obj.get("socket", []):
                pos = sk["position"]
                sc = SOCK_CODE[sk["asset"]]
                socks.append([round(float(pos[0]), 2), round(float(pos[1]), 2), sc])

            attrs = []
            for at in p.get("attributes", []):
                ai = attr_enum_map[at["id"].lower()]
                oi = op_enum_map[at["op"].lower()]
                milli = int(round(float(at["value"]) * 1000))
                attrs.append([ai, oi, milli])
                used_attrs.add((ai, ATTRIBUTE_NAMES[ai]))

            entry = {
                "id": cid,
                "name": it.get("title", p["name"]),
                "cat": p.get("category", "offense"),
                "max": int(it.get("maxOwnable", p.get("maxOwnable", 1))),
                "tex": tex,
                "icon": icon,
                "cells": geom["cells"],
                "socks": socks,
            }
            if attrs:
                entry["attrs"] = attrs
            mods = p.get("modifiers", [])
            if mods:
                mname = mods[0]
                mtitle, mdesc = passive_descs.get(mname, ("", ""))
                assert mtitle and mdesc and "~" not in mdesc, f"Unresolved passive desc for {p['name']} ({mname}): {mtitle!r} / {mdesc!r}"
                entry["mod"] = mtitle
                entry["modDesc"] = mdesc
            shapes_out.append(entry)

        elif p["kind"] == "gem":
            bin_key = f"assetdata/binary/{asset_name}.bin".lower()
            src, ent = ad_map[bin_key]
            r = assetdata.Reader(src.read(ent), types, enums)
            r.take(gem_t.size)
            g_obj = r.struct(gem_t, 0)

            grid_dds = norm_dds(g_obj["gemIcon"])
            icon_dds = norm_dds(g_obj["texture"]) if g_obj.get("texture") else grid_dds.replace("grid_perk_gem_", "perk_gem_")
            if icon_dds.lower() not in dds_set:
                icon_dds = grid_dds
            assert grid_dds.lower() in dds_set, f"Missing gem grid DDS: {grid_dds}"
            assert icon_dds.lower() in dds_set, f"Missing gem icon DDS: {icon_dds}"

            attrs = []
            for at in p.get("attributes", []):
                ai = attr_enum_map[at["id"].lower()]
                oi = op_enum_map[at["op"].lower()]
                milli = int(round(float(at["value"]) * 1000))
                attrs.append([ai, oi, milli])
                used_attrs.add((ai, ATTRIBUTE_NAMES[ai]))

            gems_out.append({
                "id": cid,
                "name": it.get("title", p["name"]),
                "cat": p.get("category", "green"),
                "max": int(it.get("maxOwnable", p.get("maxOwnable", 20))),
                "icon": icon_dds,
                "grid": grid_dds,
                "attrs": attrs,
            })

    attr_meta = {}
    for ai, aname in sorted(used_attrs):
        lbl, col, is_pct = ATTR_DISPLAY.get(aname, (aname, "#FFFFFF", False))
        attr_meta[str(ai)] = {"n": lbl, "c": col, "p": is_pct}

    assert len(shapes_out) == 87, f"Expected 87 active Spiritstones, got {len(shapes_out)}"
    assert len(gems_out) == 15, f"Expected 15 active Sparks, got {len(gems_out)}"
    return {"v": 1, "attrs": attr_meta, "shapes": shapes_out, "gems": gems_out}


def main() -> None:
    cat = build_catalog()
    raw = json.dumps(cat, ensure_ascii=True, separators=(",", ":"))
    with open(OUT_JSON, "w", encoding="ascii", newline="\n") as f:
        f.write(raw)
    print(f"[ok] Wrote {OUT_JSON} ({len(raw):,d} B, {len(cat['shapes'])} shapes, {len(cat['gems'])} gems, {len(cat['attrs'])} attrs)")
    passives = [s for s in cat["shapes"] if "mod" in s]
    print(f"  Verified {len(passives)} passive Spiritstones:")
    for s in passives:
        print(f"    {s['id']} {s['mod']:14s}: {s['modDesc'][:90]}")


if __name__ == "__main__":
    main()
