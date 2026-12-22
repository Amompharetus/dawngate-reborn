"""
Dawngate Reborn compact prefix-free Base62 loadout codec (v2).

Self-contained, double-click selectable pure alphanumeric code (0-9, A-Z, a-z):
  Bit layout (MSB-first):
    - 3 bits : version = 2 (0b010 -> byte[0] is always 0x40..0x5F, never 0x00)
    - 5 bits : numShapes (0..16)
    For each Spiritstone (sorted canonically by cell, rot, catalogId):
      - 7 bits : shapeIdx (0..86 in SHAPE_IDS, or 127 + 32-bit raw catalogId)
      - 4 bits : cell (0..15)
      - 2 bits : rot (0..3)
      - 3 bits : numGems (0..7)
      If numGems > 0:
        - 1 bit : sequentialSockets (1 = sockets 0..numGems-1 in order, 0 = explicit 3-bit sockIdx per spark)
        For each Spark (sorted by sockIdx):
          - [if !sequentialSockets] 3 bits : sockIdx (0..7)
          - 4 bits : gemIdx (0..14 in GEM_IDS, or 15 + 32-bit raw catalogId)
  Zero-pad to byte boundary -> payload.
  Append 8-bit CRC-8 (poly=0x07, init=0xA5) over payload.
  Encode [payload..., crc8] as big-endian Base62 (0-9A-Za-z), no prefix, no symbols.

Matches LoadoutShare.as bit-for-bit.
"""

from typing import Any, Dict, List

B62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
B62_MAP = {ch: i for i, ch in enumerate(B62)}

# Canonical ascending Spiritstone catalogID table (87 entries, must match LoadoutShare.as)
SHAPE_IDS: List[int] = [
    279208843, 279208844, 279208845, 279208846, 279208847, 279208848, 279208849, 279208850,
    279208851, 279208852, 279208853, 279208854, 279208855, 279208856, 279208857, 279208858,
    279208859, 279208860, 279208861, 279208862, 279208863, 279208864, 279208865, 279208866,
    279208867, 279208868, 279208869, 279208870, 279208871, 279208872, 279208873, 279208874,
    279208875, 279208876, 279208877, 279208878, 279208879, 279208880, 279208881, 279208882,
    279208883, 279208884, 279208885, 279208886, 279208888, 279739361, 279739362, 279739363,
    280534860, 280534885, 280534890, 280535106, 280535195, 280535251, 280535464, 280535739,
    280536161, 280536289, 280536446, 280536578, 280536654, 280536693, 280540925, 281825676,
    281825677, 281825678, 281825679, 287856838, 287856839, 287856840, 287856841, 287856842,
    287856843, 287856844, 287856845, 287856846, 287856847, 287856848, 287856849, 287856850,
    287856851, 287856852, 287856853, 288445370, 291982128, 292518941, 292526211,
]

# Canonical ascending Spark catalogID table (15 entries, must match LoadoutShare.as)
GEM_IDS: List[int] = [
    279208832, 279208833, 279208834, 279208835, 279208836, 279208837, 279208838, 279208839,
    279739442, 280536869, 281832550, 281832551, 281832552, 281832553, 281832554,
]

SHAPE_ID_TO_IDX = {cid: i for i, cid in enumerate(SHAPE_IDS)}
GEM_ID_TO_IDX = {cid: i for i, cid in enumerate(GEM_IDS)}


def crc8(data: bytes) -> int:
    crc = 0xA5
    for b in data:
        crc ^= b
        for _ in range(8):
            if crc & 0x80:
                crc = ((crc << 1) ^ 0x07) & 0xFF
            else:
                crc = (crc << 1) & 0xFF
    return crc


def _bytes_to_b62(raw: bytes) -> str:
    n = int.from_bytes(raw, "big")
    if n == 0:
        return B62[0]
    out = []
    while n > 0:
        n, r = divmod(n, 62)
        out.append(B62[r])
    out.reverse()
    return "".join(out)


def _b62_to_bytes(code: str) -> bytes | None:
    if not code or len(code) < 3 or len(code) > 128 or code[0] == "0":
        return None
    n = 0
    for ch in code:
        d = B62_MAP.get(ch)
        if d is None:
            return None
        n = n * 62 + d
    if n == 0:
        return None
    blen = (n.bit_length() + 7) // 8
    return n.to_bytes(blen, "big")


def encode_loadout(shapes: List[Dict[str, Any]]) -> str:
    """Encode a list of {catalogId, cell, rot, gems:[{sockIdx, catalogId}]} into a compact Base62 code."""
    canon = sorted(
        shapes[:16],
        key=lambda s: (int(s["cell"]), int(s["rot"]) & 3, int(s["catalogId"])),
    )

    out = bytearray()
    cur = 0
    nbits = 0

    def write_bits(val: int, bits: int) -> None:
        nonlocal cur, nbits
        for bi in range(bits - 1, -1, -1):
            cur = (cur << 1) | ((val >> bi) & 1)
            nbits += 1
            if nbits == 8:
                out.append(cur & 0xFF)
                cur = 0
                nbits = 0

    write_bits(2, 3)  # version = 2
    write_bits(len(canon), 5)

    for s in canon:
        cid = int(s["catalogId"])
        if cid in SHAPE_ID_TO_IDX:
            write_bits(SHAPE_ID_TO_IDX[cid], 7)
        else:
            write_bits(127, 7)
            write_bits(cid & 0xFFFFFFFF, 32)
        write_bits(int(s["cell"]) & 0xF, 4)
        write_bits(int(s["rot"]) & 0x3, 2)

        gems = sorted(s.get("gems", [])[:7], key=lambda g: int(g["sockIdx"]))
        write_bits(len(gems), 3)
        if gems:
            is_seq = all(int(g["sockIdx"]) == idx for idx, g in enumerate(gems))
            write_bits(1 if is_seq else 0, 1)
            for g in gems:
                if not is_seq:
                    write_bits(int(g["sockIdx"]) & 0x7, 3)
                gcid = int(g["catalogId"])
                if gcid in GEM_ID_TO_IDX:
                    write_bits(GEM_ID_TO_IDX[gcid], 4)
                else:
                    write_bits(15, 4)
                    write_bits(gcid & 0xFFFFFFFF, 32)

    if nbits > 0:
        out.append((cur << (8 - nbits)) & 0xFF)

    payload = bytes(out)
    return _bytes_to_b62(payload + bytes([crc8(payload)]))


def decode_loadout(code: str) -> List[Dict[str, Any]] | None:
    """Decode a compact Base62 loadout code back into shapes/gems, or None if invalid."""
    cleaned = "".join(ch for ch in (code or "") if ord(ch) > 32)
    raw = _b62_to_bytes(cleaned)
    if raw is None or len(raw) < 2:
        return None
    payload, want_crc = raw[:-1], raw[-1]
    if crc8(payload) != want_crc:
        return None

    total_bits = len(payload) * 8
    bit_pos = 0

    def read_bits(bits: int) -> int | None:
        nonlocal bit_pos
        if bit_pos + bits > total_bits:
            return None
        val = 0
        for _ in range(bits):
            b = payload[bit_pos >> 3]
            bit = (b >> (7 - (bit_pos & 7))) & 1
            val = (val << 1) | bit
            bit_pos += 1
        return val

    ver = read_bits(3)
    if ver != 2:
        return None
    num_shapes = read_bits(5)
    if num_shapes is None or num_shapes > 16:
        return None

    shapes = []
    for _ in range(num_shapes):
        sidx = read_bits(7)
        if sidx is None:
            return None
        if sidx == 127:
            cid = read_bits(32)
            if cid is None:
                return None
        elif sidx < len(SHAPE_IDS):
            cid = SHAPE_IDS[sidx]
        else:
            return None

        cell = read_bits(4)
        rot = read_bits(2)
        num_gems = read_bits(3)
        if cell is None or rot is None or num_gems is None or num_gems > 7:
            return None

        gems = []
        if num_gems > 0:
            is_seq = read_bits(1)
            if is_seq is None:
                return None
            for k in range(num_gems):
                if is_seq == 1:
                    sock = k
                else:
                    sock = read_bits(3)
                    if sock is None:
                        return None
                gidx = read_bits(4)
                if gidx is None:
                    return None
                if gidx == 15:
                    gcid = read_bits(32)
                    if gcid is None:
                        return None
                elif gidx < len(GEM_IDS):
                    gcid = GEM_IDS[gidx]
                else:
                    return None
                gems.append({"sockIdx": sock, "catalogId": gcid})

        shapes.append({"catalogId": cid, "cell": cell, "rot": rot, "gems": gems})

    rem = total_bits - bit_pos
    if rem >= 8:
        return None
    if rem > 0 and read_bits(rem) != 0:
        return None

    return shapes


if __name__ == "__main__":
    sample = [
        {"catalogId": 279208843, "cell": 0, "rot": 0, "gems": [
            {"sockIdx": 0, "catalogId": 279208838},
            {"sockIdx": 1, "catalogId": 279208838},
            {"sockIdx": 2, "catalogId": 279208838},
            {"sockIdx": 3, "catalogId": 279208838},
        ]},
        {"catalogId": 279208844, "cell": 2, "rot": 0, "gems": [
            {"sockIdx": 0, "catalogId": 279208835},
            {"sockIdx": 1, "catalogId": 279208835},
        ]},
        {"catalogId": 279208845, "cell": 10, "rot": 0, "gems": [
            {"sockIdx": 0, "catalogId": 279208832},
        ]},
        {"catalogId": 279208845, "cell": 15, "rot": 2, "gems": [
            {"sockIdx": 0, "catalogId": 279208832},
        ]},
    ]
    c = encode_loadout(sample)
    d = decode_loadout(c)
    assert d == sample, (d, sample)
    print(f"Self-test OK: Starter = {c} ({len(c)} chars)")
