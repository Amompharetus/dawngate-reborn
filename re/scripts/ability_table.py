#!/usr/bin/env python3
"""Makes client_ui/hud/AbilityTable.as from a JSON of the values in the game's ability scripts.

The JSON is not part of the repository. Run this again whenever it is rebuilt, for example after a
balance change:
    python3 -I re/scripts/ability_table.py ability-values.json
One line per ability, keyed by script id (the ability button's mRollOverId):
    id|type|damage kinds|tags|power|ranked
  type   : Skillshot, Target, Ground target, Self cast, Burst, Cone, Line area ("" if unknown)
  kinds  : Physical, Magical (from descriptors)
  tags   : Projectile, Area, Dash, Melee, Damage over time
  power  : share of Power in percent, "40" or "40 to 80" ("" if the script has none)
  ranked : label=v/v/v;label=v/v/v   (values per rank, rounded)
"""
import json, os, sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
OUT = os.path.join(ROOT, "client_ui", "hud", "AbilityTable.as")

TYPES = {"Line": "Skillshot", "TargetedLine": "Skillshot", "TargetedLineCone": "Skillshot", "Target": "Target",
         "Targeted": "Target", "Targets": "Target", "Circle": "Ground target", "Self": "Self cast",
         "Burst": "Burst around you", "Cone": "Cone", "ConeBurst": "Cone", "LineWall": "Line area"}
TAGS = [("IsProjectile", "Projectile"), ("IsAoE", "Area"), ("IsHighMobility", "Dash"), ("IsMelee", "Melee"),
        ("IsDoT", "Damage over time")]


def label(name):
    out = ""
    for i, c in enumerate(name):
        if c.isupper() and i > 0 and not name[i - 1].isupper():
            out += " "
        out += c.lower()
    out = out.replace("aoe", "area").replace("q1", "Q1").replace("e ", "E ", 1 if out.startswith("e ") else 0)
    if out.startswith("w ") or out.startswith("e "):
        out = out[0].upper() + out[1:]
    return out[0].upper() + out[1:]


def num(v):
    v = round(float(v), 2)
    return str(int(v)) if v == int(v) else ("%g" % v)


def descs(a):
    d = a.get("descriptors", [])
    return [d] if isinstance(d, str) else list(d)


def power_share(ratios):
    """The damage coefficients (or, without one, the heal and shield ones) are shares of Power."""
    def pick(words):
        out = []
        for n, v in ratios.items():
            low = n.lower()
            if isinstance(v, list):
                v = v[0] if len(set(v)) == 1 else None
            if not isinstance(v, (int, float)) or not 0.01 <= v <= 5:
                continue
            if any(w in low for w in ("percent", "time", "duration", "health", "perstack", "pershaper", "chargeratio", "maxbonus", "splashratio", "ultheal")):
                continue
            if any(w in low for w in words):
                out.append(v)
        return out
    vs = pick(("damagecoef", "powerratio", "aoecoef", "cleavecoef", "basiccoef", "executecoef", "q1coef", "coefficientprimary", "coefficientsecondary", "coefficientmalice", "coefficientdespair")) or pick(("heal", "shield"))
    if not vs:
        return ""
    lo, hi = num(min(vs) * 100), num(max(vs) * 100)
    return lo if lo == hi else lo + " to " + hi


def line(sid, a):
    ds = descs(a)
    kinds = [k for k, n in (("Physical", "IsPhysicalDamage"), ("Magical", "IsMagicalDamage")) if n in ds]
    tags = [t for n, t in TAGS if n in ds]
    power = power_share(a.get("ratios") or {})
    ranked = []
    src = dict(a.get("ranked") or {})
    if not src:
        # 24 abilities keep their rank values only in their modifier scripts: take the damage, heal and shield ones
        for m in (a.get("mod") or {}).values():
            for n, vs in (m.get("ranked") or {}).items():
                if any(w in n.lower() for w in ("damage", "heal", "shield")) and n not in src:
                    src[n] = vs
    for n, vs in src.items():
        if any(w in n.lower() for w in ("speed", "slow")):
            continue  # misleading names in the scripts (a slow is called movespeedIncrease): the game's text says it
        if isinstance(vs, list) and len(vs) > 1 and all(isinstance(x, (int, float)) for x in vs):
            pct = all(0 < abs(x) < 1 for x in vs) and "duration" not in n.lower()
            if len(set(vs)) == 1:
                continue
            ranked.append(label(n) + "=" + "/".join((num(x * 100) + "%") if pct else num(x) for x in vs))
    f = [sid, TYPES.get(a.get("castType"), ""), ",".join(kinds), ",".join(tags), power, ";".join(ranked[:5])]
    return "|".join(x.replace("|", " ").replace("\n", " ") for x in f)


def main():
    d = json.load(open(sys.argv[1]))
    # keyed in lower case: the game's own ids differ in case (LoreMaster / Loremaster); the client looks up lower case
    lines = [line(k.lower(), d[k]) for k in sorted(d)]
    body = "\\n".join(l.replace("\\", "\\\\").replace('"', '\\"') for l in lines)
    as3 = ('package {\n'
           '    // made by re/scripts/ability_table.py from the values in the game\'s own ability\n'
           '    // scripts: do not edit by hand. One line per ability: id|type|damage kinds|tags|power|ranked\n'
           '    internal class AbilityTable {\n'
           '        internal static const DATA:String = "' + body + '";\n'
           '    }\n'
           '}\n')
    open(OUT, "w").write(as3)
    print("%d abilities -> %s (%d bytes)" % (len(lines), OUT, len(as3)))


if __name__ == "__main__":
    main()
