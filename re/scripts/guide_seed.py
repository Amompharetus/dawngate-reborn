"""Turn Decade's text guides (guides-text/<shaper>-<role>.md) into the guides dgserver adds at its first start
(server/internal/dgserver/guideseed/decade.json, --guides-seed): one public guide per text guide, sections as the text
has them, the game's item asset names, within the guide limits (server/internal/guides: 12 sections of 12 items,
titles 24, tips 80, description 200).

    python3 -I re/scripts/guide_seed.py <guides-text dir> <dgitems.json> server/internal/dgserver/guideseed/decade.json
"""
import json, os, re, sys

PC = {'amarynth': 'TidalQueen', 'ashabel': 'Dancer', 'basko': 'Enforcer', 'cerulean': 'Warden',
      'desecrator': 'Desecrator', 'dibs': 'Dreamer', 'faris': 'Golem', 'fenmore': 'Alpha', 'flin': 'HuTank',
      'freia': 'Survivor', 'kahgen': 'Raider', 'kensu': 'Savage', 'kindra': 'ShadowAssassin',
      'kingofmasks': 'KingOfMasks', 'marah': 'Druid', 'mina': 'Doll', 'moya': 'Otter', 'petrus': 'Artificer',
      'renzo': 'Sculptor', 'rezen': 'Sculptor', 'sakari': 'SnowQueen', 'salous': 'Penitent', 'tess': 'SkyCaptain',
      'varion': 'Gunman', 'vex': 'Creature', 'viridian': 'DeepOne', 'viyana': 'BloodMage', 'voluc': 'WarlockKnight',
      'zalgus': 'LoreMaster'}
ROLES = {'hunter': 'Hunter', 'gladiator': 'Gladiator', 'tactician': 'Tactician', 'predator': 'Predator'}
SKIP = re.compile(r'loadout|skill order|spellbook|playstyle|notes', re.I)
MAX_SEC, MAX_ITEMS, MAX_SEC_TITLE, MAX_TIP, MAX_DESC, MAX_TITLE = 12, 12, 24, 80, 200, 40
SPELLS = {'Blink', 'Blitz', 'Vanquish', 'Wither', 'Dispel', 'Bastion', 'Stasis', 'Drain', 'Tailwind', 'Ignite',
          'Rejuvenate', 'Panacea', 'Reveal', 'Heal', 'Fortify', 'Shroud', 'Recall'}


def clip(s, n):
    s = re.sub(r'\s+', ' ', s.replace('>', '\u203a').replace('<', '\u2039').replace('*', '').replace('`', '')).strip()
    if len(s) <= n:
        return s
    cut = s[:n - 1].rsplit(' ', 1)[0].rstrip(' ,;:-')
    return cut + '\u2026'


def title_of(s):
    """A heading as a section title: no markup or brackets, cut at a word to the title limit."""
    s = re.sub(r'\s*\(.*?\)', '', s.replace('*', '').replace('`', '')).strip().rstrip(':')
    s = s[:1].upper() + s[1:]
    while len(s) > MAX_SEC_TITLE and ' ' in s:
        s = s.rsplit(' ', 1)[0].rstrip(' ,;:-')
    return s[:MAX_SEC_TITLE]


def items_in(text, by_name):
    """The items a line names, in order: "3x Vitality Potion" thrice, "(or Oppression)" too, unknown words left out."""
    out = []
    text = text.replace('(', ',').replace(')', ',')
    for part in re.split(r',|\+|/|\bor\b|\band\b|;', text):
        p = part.strip().strip('.').strip()
        m = re.match(r'(\d+)\s*x\s+(.*)', p, re.I)
        n = 1
        if m:
            n, p = int(m.group(1)), m.group(2)
        p = re.sub(r'^(only|then|late game|early)\s+', '', p, flags=re.I).strip()
        key = p.lower()
        if key in by_name:
            out += [by_name[key]] * n
    return out


def parse(path, by_name):
    lines = open(path, encoding='utf-8').read().splitlines()
    head = lines[1] if len(lines) > 1 else ''
    m = re.match(r'(\w+)\s*\(([^)]*)\)', head)
    role_word = head.split()[0].lower() if head else ''
    title = (m.group(2) if m else '').strip()
    secs, cur, skill, desc, spells, code = [], None, [], [], [], ''
    mode = ''
    for raw in lines[2:]:
        line = raw.strip()
        if line.startswith('## '):
            h = line[3:].strip().rstrip(':')
            mode = 'skip'
            cur = None
            if re.match(r'skill order', h, re.I):
                mode = 'skill'
            elif re.match(r'spellbook', h, re.I):
                mode = 'spells'
            elif re.match(r'loadout codes?', h, re.I):
                mode = 'code'
            elif re.match(r'situational', h, re.I):
                mode = 'sit'
            elif not SKIP.search(h):
                mode = 'sec'
                cur = {'t': title_of(h), 'items': []}
                secs.append(cur)
            continue
        if not line:
            continue
        if mode == 'skill':
            if not skill:
                ks = re.findall(r'\b([QWE])\b', line)
                if len(ks) >= 3 and len(set(ks[:3])) == 3:
                    skill = ks[:3]
                    continue
            desc.append(line.lstrip('-# ').strip())
        elif mode == 'spells':
            if not spells:
                spells = [s for s in re.findall(r'[A-Z][a-z]+', line) if s in SPELLS]
        elif mode == 'code':
            c = re.search(r'`([^`]+)`', line)
            if c and not code:
                code = c.group(1)
        elif mode == 'sec' and cur is not None:
            if line.startswith('-'):
                if 'tip' not in cur:
                    cur['tip'] = clip(line.lstrip('- ').strip(), MAX_TIP)
            else:
                cur['items'] += items_in(line, by_name)
        elif mode == 'sit':
            if line.startswith('-'):
                if secs and secs[-1].get('sit') and 'tip' not in secs[-1]:
                    secs[-1]['tip'] = clip(line.lstrip('- ').strip(), MAX_TIP)
                continue
            if ':' in line:
                label, rest = line.split(':', 1)
                if ',' in label or len(label.split()) > 4:
                    # advice, not a list of picks: the last section's tip
                    if secs and 'tip' not in secs[-1]:
                        secs[-1]['tip'] = clip(line, MAX_TIP)
                    continue
                note = re.findall(r'\(([^)]*)\)', rest)
                s = {'t': title_of(label), 'items': items_in(re.sub(r'\([^)]*\)', '', rest), by_name), 'sit': True}
                if note:
                    s['tip'] = clip(note[0][:1].upper() + note[0][1:], MAX_TIP)
                secs.append(s)
    out = []
    for s in secs:
        its, seen = [], []
        for i in s['items']:
            its.append(i)
        if not its:
            continue
        sec = {'t': s['t'], 'items': [{'id': i} for i in its[:MAX_ITEMS]]}
        if s.get('tip'):
            sec['tip'] = s['tip']
        out.append(sec)
    if len(out) > MAX_SEC:
        # the rest of the situational picks in one last section
        rest = []
        for sec in out[MAX_SEC - 1:]:
            for it in sec['items']:
                if it not in rest:
                    rest.append(it)
        out = out[:MAX_SEC - 1] + [{'t': 'Situational', 'items': rest[:MAX_ITEMS]}]
    g = {'role': ROLES.get(role_word, ''), 'title': clip(title[:1].upper() + title[1:] if title else ROLES.get(role_word, '') + ' build', MAX_TITLE),
         'vis': 'public', 'sec': out}
    if desc:
        g['desc'] = clip(' '.join(desc), MAX_DESC)
    if skill:
        g['skill'] = skill
    if spells:
        g['spells'] = spells[:6]
    if code and len(code) <= 48:
        g['loadout'] = code
    return g


def main(src, items_json, out):
    data = json.load(open(items_json, encoding='utf-8'))
    items = data['items'] if isinstance(data, dict) else data
    by_name = {i['name'].lower(): i['id'] for i in items if i.get('kind') != 'spell'}
    by_name['healing potion'] = by_name.get('vitality potion')
    guides = []
    for f in sorted(os.listdir(src)):
        if not f.endswith('.md') or '-' not in f:
            continue
        shaper, role = f[:-3].rsplit('-', 1)
        if shaper not in PC or role not in ROLES:
            continue
        g = parse(os.path.join(src, f), by_name)
        if not g['sec'] or not g['role']:
            print('skipped', f, file=sys.stderr)
            continue
        g = {'shaper': PC[shaper], **g}
        guides.append(g)
    with open(out, 'w', encoding='utf-8') as fh:
        json.dump(guides, fh, ensure_ascii=False, indent=1)
        fh.write('\n')
    print(len(guides), 'guides for', len({g['shaper'] for g in guides}), 'Shapers ->', out)


if __name__ == '__main__':
    main(*sys.argv[1:4])
