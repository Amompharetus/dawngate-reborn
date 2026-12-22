#!/usr/bin/env python3
"""Compile ShopRefund.as (+ ShopVim.as) with Apache Flex SDK 4.16.1 into itemshop_tags.hex."""
import os
import struct
import subprocess
import tempfile
import zlib

HERE = os.path.dirname(os.path.abspath(__file__))
SRC_ROOT = os.path.dirname(os.path.dirname(HERE))
PROJECT_ROOT = os.path.dirname(SRC_ROOT)

JAVA = r"C:\Program Files\Android\Android Studio\jbr\bin\java.exe"
FLEX = os.path.join(PROJECT_ROOT, "OpenDawngateServer", "tools", "flex_sdk_4.16.1")
PLAYERGLOBAL = os.path.join(PROJECT_ROOT, "OpenDawngateServer", "tools", "ffdec_26.3.0", "flashlib", "playerglobal32_0.swc")
OUT_HEX = os.path.join(SRC_ROOT, "server", "internal", "setup", "moviepatch", "itemshop_tags.hex")


def extract_abc(swf: bytes) -> bytes:
    body = zlib.decompress(swf[8:]) if swf[:3] == b"CWS" else swf[8:]
    nbits = body[0] >> 3
    rect_bytes = ((5 + 4 * nbits) + 7) // 8
    p = rect_bytes + 4
    while p + 2 <= len(body):
        hdr = struct.unpack_from("<H", body, p)[0]
        p += 2
        code, ln = hdr >> 6, hdr & 0x3F
        if ln == 0x3F:
            ln = struct.unpack_from("<I", body, p)[0]
            p += 4
        tag_body = body[p : p + ln]
        p += ln
        if code == 82:
            nul = tag_body.index(0, 4)
            return tag_body[nul + 1 :]
    raise RuntimeError("No DoABC tag found in compiled SWF")


def make_tag(code: int, payload: bytes) -> bytes:
    if len(payload) < 0x3F and code != 82:
        return struct.pack("<H", (code << 6) | len(payload)) + payload
    return struct.pack("<HI", (code << 6) | 0x3F, len(payload)) + payload


def build_symbol_class(pairs: list[tuple[int, str]]) -> bytes:
    buf = struct.pack("<H", len(pairs))
    for cid, name in pairs:
        buf += struct.pack("<H", cid) + name.encode("ascii") + b"\x00"
    return make_tag(76, buf)


def main() -> None:
    with tempfile.TemporaryDirectory() as td:
        swf_path = os.path.join(td, "ShopRefund.swf")
        cmd = [
            JAVA, "-Xmx512m",
            "-Dsun.io.useCanonCaches=false",
            "-Djava.util.Arrays.useLegacyMergeSort=true",
            "-jar", os.path.join(FLEX, "lib", "mxmlc.jar"),
            f"+flexlib={os.path.join(FLEX, 'frameworks')}",
            "-load-config=",
            f"-external-library-path={PLAYERGLOBAL}",
            f"-source-path={HERE}",
            "-target-player=11.1", "-swf-version=13",
            "-debug=false", "-optimize=true", "-default-size=1,1",
            f"-output={swf_path}", os.path.join(HERE, "ShopRefund.as"),
        ]
        res = subprocess.run(cmd, capture_output=True, text=True)
        if res.returncode != 0:
            print(res.stdout)
            print(res.stderr)
            raise RuntimeError("mxmlc failed for ShopRefund.as")
        abc = extract_abc(open(swf_path, "rb").read())

    t39 = make_tag(39, bytes.fromhex("d007010040000000"))
    t82 = make_tag(82, b"\x01\x00\x00\x00shoprefund\x00" + abc)
    t76 = build_symbol_class([(2000, "ShopRefund"), (250, "ShopVim")])
    t70 = make_tag(70, bytes.fromhex("0600d007d00700"))
    tags = t39 + t82 + t76 + t70

    # Match 100-char line wrapping (clean git diff)
    hx = tags.hex()
    lines = [hx[i : i + 100] for i in range(0, len(hx), 100)]
    with open(OUT_HEX, "w", encoding="utf-8", newline="\n") as f:
        f.write("\n".join(lines) + "\n")
    print(f"Wrote {OUT_HEX}: {len(tags)} B (DoABC={len(abc)} B)")


if __name__ == "__main__":
    main()
