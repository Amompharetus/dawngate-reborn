#!/usr/bin/env python3
"""Adds the rotating Shapers (LoginShapers.as) to the login screen a client copy really shows.

When several archives in game/Data hold the same path, the game shows the one whose archive name sorts last. This finds
that one's UI/Scaleform/LoginScreen/LoginScreen_BG.gfx (zz_zzChatLevel.snap in v1.1.8), adds one class to it and writes
the result as zz_zzzLoginShapers.snap, which sorts after it. No file of the copy is changed, and deleting the two added
files takes everything back. Run it again after any change to the login movie: the new file holds a copy of that movie.
The pictures are in zz_LoginShapers.snap, which doesn't change.

    python add_login_shapers.py "<client>/game/Data"              writes both files into the client
    python add_login_shapers.py "<client>/game/Data" --out <dir>  writes them there instead
Python 3.8 or newer, nothing else to install.
"""
import argparse
import os
import shutil
import struct
import sys
import zlib

HERE = os.path.dirname(os.path.abspath(__file__))
MOVIE = "UI/Scaleform/LoginScreen/LoginScreen_BG.gfx"
OUT = "zz_zzzLoginShapers.snap"
ART = "zz_LoginShapers.snap"
CLASS, CHAR_ID, DEPTH = b"LoginShapers", 2010, 2010


class Problem(Exception):
    pass


def unsnappy(src, size):
    pos = 0
    while src[pos] & 0x80:
        pos += 1
    pos += 1
    out = bytearray()
    while pos < len(src):
        t = src[pos]
        pos += 1
        if t & 3 == 0:
            n = t >> 2
            if n >= 60:
                k = n - 59
                n = int.from_bytes(src[pos:pos + k], "little")
                pos += k
            out += src[pos:pos + n + 1]
            pos += n + 1
            continue
        if t & 3 == 1:
            n, off = ((t >> 2) & 7) + 4, ((t >> 5) << 8) | src[pos]
            pos += 1
        else:
            k = 2 if t & 3 == 2 else 4
            n, off = (t >> 2) + 1, int.from_bytes(src[pos:pos + k], "little")
            pos += k
        if not 0 < off <= len(out):
            raise Problem("damaged archive entry")
        for _ in range(n):
            out.append(out[-off])
    if len(out) != size:
        raise Problem("damaged archive entry")
    return bytes(out)


def snappy(src):
    """Literals only: valid Snappy without compression (the movie inside is small)."""
    out, n = bytearray(), len(src)
    while n >= 0x80:
        out.append(n & 0x7F | 0x80)
        n >>= 7
    out.append(n)
    for i in range(0, len(src), 1 << 16):
        part = src[i:i + (1 << 16)]
        out += bytes([61 << 2]) + struct.pack("<H", len(part) - 1) + part
    return bytes(out)


def read_entry(path, wanted):
    """The bytes of one entry, or None."""
    with open(path, "rb") as f:
        head = f.read(32)
        if head[:4] != b"pans":
            raise Problem(f"{path} is not a .snap archive")
        count, names_size = struct.unpack_from("<II", head, 8)
        end = f.seek(0, 2)
        f.seek(end - names_size - 32 * count)
        index, names = f.read(32 * count), f.read(names_size)
        for i in range(count):
            v = struct.unpack_from("<8I", index, 32 * i)
            if names[v[0]:names.index(b"\0", v[0])].decode("utf-8", "replace").lower() == wanted.lower():
                f.seek(v[6])
                raw = f.read(v[2])
                return raw if v[7] & 1 else unsnappy(raw, v[1])
    return None


def add_class(movie, tags):
    if movie[:3] not in (b"CFX", b"CWS"):
        raise Problem("the login movie is not a compressed Scaleform movie")
    body = zlib.decompress(movie[8:])
    pos = (5 + 4 * (body[0] >> 3) + 7) // 8 + 4
    show = None
    while pos < len(body):
        (h,) = struct.unpack_from("<H", body, pos)
        code, n, start = h >> 6, h & 0x3F, pos + 2
        if n == 0x3F:
            (n,) = struct.unpack_from("<I", body, start)
            start += 4
        if code == 76 and CLASS + b"\0" in body[start:start + n]:
            raise Problem("the login movie has LoginShapers already")
        if code in (39, 2, 22, 32, 37, 83) and struct.unpack_from("<H", body, start)[0] == CHAR_ID:
            raise Problem(f"the login movie uses character {CHAR_ID} already")
        if code == 70 and struct.unpack_from("<H", body, start + 2)[0] == DEPTH:
            raise Problem(f"the login movie uses depth {DEPTH} already")
        if code == 1 and show is None:
            show = pos
        if code == 0:
            break
        pos = start + n
    if show is None:
        raise Problem("the login movie has no frame")
    (length,) = struct.unpack_from("<I", movie, 4)
    return movie[:4] + struct.pack("<I", length + len(tags)) + zlib.compress(body[:show] + tags + body[show:], 9)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("data", help="the client's game/Data folder")
    ap.add_argument("--out", help="write the two files here, not into the client")
    ap.add_argument("--movie-only", action="store_true", help=f"write {OUT} only; {ART} never changes")
    a = ap.parse_args()
    if not os.path.isfile(os.path.join(a.data, "LoginScreen.snap")):
        raise Problem(f"{a.data} is not a client's game/Data folder (no LoginScreen.snap)")
    names = sorted((n for n in os.listdir(a.data) if n.lower().endswith(".snap") and n.lower() != OUT.lower()), key=str.lower)
    movie = source = None
    for n in names:
        found = read_entry(os.path.join(a.data, n), MOVIE)
        if found is not None:
            movie, source = found, n
    if movie is None:
        raise Problem(f"no archive has {MOVIE}")
    if source.lower() > OUT.lower():
        raise Problem(f"{source} has the login movie and sorts after {OUT}: rename OUT in this script")
    with open(os.path.join(HERE, "source", "LoginShapers_tags.hex")) as f:
        tags = bytes.fromhex(f.read())
    blob = add_class(movie, tags)
    packed, name = snappy(blob), MOVIE.encode() + b"\0"
    data = b"pans" + struct.pack("<HHII", 0x200, 1, 1, len(name)) + b"\0" * 16 + packed
    data += struct.pack("<8I", 0, len(blob), len(packed), 0, 0, 0, 32, 0) + name
    out = a.out or a.data
    os.makedirs(out, exist_ok=True)
    tmp = os.path.join(out, OUT + ".tmp")
    with open(tmp, "wb") as f:
        f.write(data)
    if read_entry(tmp, MOVIE) != blob:
        raise Problem("the new archive does not read back")
    art = os.path.join(out, ART)
    if a.movie_only:
        os.replace(tmp, os.path.join(out, OUT))
        print(f"login movie from {source}\nwrote {os.path.join(out, OUT)} ({len(data):,} bytes)")
        return
    if not os.path.exists(art) or not os.path.samefile(os.path.join(HERE, ART), art):
        shutil.copyfile(os.path.join(HERE, ART), art)
    os.replace(tmp, os.path.join(out, OUT))
    print(f"login movie from {source}\nwrote {os.path.join(out, OUT)} ({len(data):,} bytes) and {ART} ({os.path.getsize(art):,} bytes)")


if __name__ == "__main__":
    try:
        main()
    except (Problem, OSError, ValueError, zlib.error, struct.error) as e:
        sys.exit(f"STOPPED, nothing changed: {e}")
