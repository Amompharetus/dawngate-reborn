"""
Rebuild Dawngate Offline client archive `zz_zzChatLevel.snap` cleanly from the 3 live base snaps:
  1. zz_CollectionItems.snap :: UI/Scaleform/CDN/swf/code/UIRuntime.gfx
  2. Scaleform.snap          :: UI/Scaleform/UIContainer.gfx
  3. zz_Chat.snap            :: UI/Scaleform/Global/Chat.gfx

Note on filename (`zz_zzChatLevel.snap`): Windows NTFS `FindFirstFileW("*.snap")` enumerates in
case-insensitive `$UpCase` order where `'Z'` (0x5A) < `'_'` (0x5F), so `zzz_*.snap` sorted *before*
`zz_*.snap` and was silently overwritten by `zz_CollectionItems.snap` and `zz_Chat.snap`! Using
`zz_zzChatLevel.snap` (`ZZ_ZZ...`) sorts strictly last in both NTFS `$UpCase` and ASCII order.

Behavior implemented in BaseChatWindow & GameChatWindow:
  - Adds two public Boolean slot traits on BaseChatWindow:
      * m_dgPractice:Boolean    (default false)
      * m_dgFocusProbed:Boolean (default false)
  - GameChatWindow::Activate():
      Resets m_dgPractice = false, m_dgFocusProbed = false, and sends
      ExternalInterface.call("MaxisChat.SendEmote", 1000) to probe the host.
  - GameChatWindow::OnAcquireFocus():
      If (!m_dgPractice && !m_dgFocusProbed): sets m_dgFocusProbed = true and sends
      ExternalInterface.call("MaxisChat.SendEmote", 1000) as a safety-net probe.
  - GameChatWindow::OnGameSystemMessage(contents, type):
      If (contents == "Surrender is not available to spectators"
          && !ExternalInterface.call("Global.IsPlayerSpectating")):
        sets this.m_dgPractice = true and returns silently (zero chat output, zero fade reset).
      Otherwise runs original OnGameSystemMessage untouched.
  - BaseChatWindow::ProcessCommand(input):
      When GetCommand() returns null:
        If (this is GameChatWindow && this.m_dgPractice):
          * /level <1-20> or /lvl <1-20> -> SendEmote(1000 + n), "Level set to <n>" / "Usage: /level <1-20>"
          * /vim <1-1000000>             -> SendEmote(100000 + v), "Granted <v> Vim" / "Usage: /vim <1-1000000>"
        Otherwise falls through straight to original _OnCommandNotFound(tokens[0]) ("Command not found : <cmd>").
"""

import hashlib
import os
import shutil
import struct
import sys
import zlib

BASE = r"C:\Users\Amompharetus\Desktop\Personal\Games\Dawngate Project"
sys.path.insert(0, os.path.join(BASE, r"OpenDawngateServer\re\scripts"))
import patch_login_movie
import snap

DATA_DIR = os.path.join(BASE, r"Dawngate Offline\Dawngate-Data\client\Dawngate\game\Data")
OUT_SNAP = os.path.join(DATA_DIR, "zz_zzChatLevel.snap")
BAK_SNAP = os.path.join(BASE, r"Rezen\work\zzz_ChatLevel.snap.pre_practice.bak")
HUDPING_DIR = os.path.join(BASE, r"Dawngate Reborn-src\client_ui\hudping")

SPECTATOR_SURRENDER_STR = "Surrender is not available to spectators"
HELP_LEVEL_HTML    = "<li><font color='#ED9D1C'><b>/level /lvl [<i>1-20</i>]</b></font> set your Shaper level.</li>"
HELP_BOTLEVEL_HTML = "<li><font color='#ED9D1C'><b>/level bots [<i>1-20</i>]</b></font> set level for all bots.</li>"
HELP_VIM_HTML      = "<li><font color='#ED9D1C'><b>/vim [<i>1-1000000</i>]</b></font> grant Vim.</li>"
HELP_CDOFF_HTML    = "<li><font color='#ED9D1C'><b>/cooldownsoff /cdsoff</b></font> disable ability, spell, and item cooldowns.</li>"
HELP_CDON_HTML     = "<li><font color='#ED9D1C'><b>/cooldownson /cdson</b></font> re-enable cooldowns.</li>"
HELP_RESPAWN_HTML  = "<li><font color='#ED9D1C'><b>/respawn</b></font> respawn immediately if dead.</li>"
HELP_PAUSE_HTML    = "<li><font color='#ED9D1C'><b>/pause /stop /s</b></font> pause the game (Custom &amp; Practice).</li>"
HELP_UNPAUSE_HTML  = "<li><font color='#ED9D1C'><b>/unpause /resume</b></font> resume the game after 5 seconds (Custom &amp; Practice).</li>"


# ---------------------------------------------------------------------------
# U30 / S24 / S32 codecs
# ---------------------------------------------------------------------------
def read_u30(b, p):
    res = 0
    shift = 0
    while True:
        byte = b[p]; p += 1
        res |= (byte & 0x7F) << shift
        if not (byte & 0x80):
            return res, p
        shift += 7

def write_u30(v):
    assert v >= 0
    v &= 0xFFFFFFFF
    out = bytearray()
    while True:
        byte = v & 0x7F
        v >>= 7
        if v:
            out.append(byte | 0x80)
        else:
            out.append(byte)
            return bytes(out)

def read_s32(b, p):
    v, p = read_u30(b, p)
    if v & 0x80000000:
        v -= 0x100000000
    return v, p

def write_s32(v):
    return write_u30(v & 0xFFFFFFFF)

def read_s24(b, p):
    v = b[p] | (b[p + 1] << 8) | (b[p + 2] << 16)
    if v & 0x800000:
        v -= 0x1000000
    return v, p + 3

def write_s24(v):
    assert -0x800000 <= v <= 0x7FFFFF
    v &= 0xFFFFFF
    return bytes((v & 0xFF, (v >> 8) & 0xFF, (v >> 16) & 0xFF))


# ---------------------------------------------------------------------------
# Full lossless ABC File parser & serializer
# ---------------------------------------------------------------------------
class ABCFile:
    def __init__(self, data: bytes):
        p = 0
        self.minor, self.major = struct.unpack_from("<HH", data, p); p += 4

        # Constant pool
        cnt, p = read_u30(data, p)
        self.ints_cnt_raw = cnt
        self.ints = []
        for _ in range(max(0, cnt - 1)):
            v, p = read_s32(data, p); self.ints.append(v)

        cnt, p = read_u30(data, p)
        self.uints_cnt_raw = cnt
        self.uints = []
        for _ in range(max(0, cnt - 1)):
            v, p = read_u30(data, p); self.uints.append(v)

        cnt, p = read_u30(data, p)
        self.doubles_cnt_raw = cnt
        self.doubles = []
        for _ in range(max(0, cnt - 1)):
            self.doubles.append(data[p:p + 8]); p += 8

        cnt, p = read_u30(data, p)
        self.strings_cnt_raw = cnt
        self.strings = []  # index i -> ABC string index i+1
        for _ in range(max(0, cnt - 1)):
            slen, p = read_u30(data, p)
            self.strings.append(data[p:p + slen])
            p += slen

        cnt, p = read_u30(data, p)
        self.namespaces_cnt_raw = cnt
        self.namespaces = []  # (kind, name_str_idx)
        for _ in range(max(0, cnt - 1)):
            k = data[p]; p += 1
            ni, p = read_u30(data, p)
            self.namespaces.append((k, ni))

        cnt, p = read_u30(data, p)
        self.ns_sets_cnt_raw = cnt
        self.ns_sets = []
        for _ in range(max(0, cnt - 1)):
            c, p = read_u30(data, p)
            items = []
            for _ in range(c):
                ni, p = read_u30(data, p); items.append(ni)
            self.ns_sets.append(items)

        cnt, p = read_u30(data, p)
        self.multinames_cnt_raw = cnt
        self.multinames = []  # (kind, payload_tuple)
        for _ in range(max(0, cnt - 1)):
            k = data[p]; p += 1
            if k in (0x07, 0x0D):
                ns, p = read_u30(data, p); nm, p = read_u30(data, p)
                self.multinames.append((k, (ns, nm)))
            elif k in (0x0F, 0x10):
                nm, p = read_u30(data, p)
                self.multinames.append((k, (nm,)))
            elif k in (0x11, 0x12):
                self.multinames.append((k, ()))
            elif k in (0x09, 0x0E):
                nm, p = read_u30(data, p); nss, p = read_u30(data, p)
                self.multinames.append((k, (nm, nss)))
            elif k in (0x1B, 0x1C):
                nss, p = read_u30(data, p)
                self.multinames.append((k, (nss,)))
            elif k == 0x1D:
                base_mn, p = read_u30(data, p)
                pc, p = read_u30(data, p)
                params = []
                for _ in range(pc):
                    pm, p = read_u30(data, p); params.append(pm)
                self.multinames.append((k, (base_mn, params)))
            else:
                raise ValueError(f"Unknown multiname kind 0x{k:x}")

        # Methods (parsed per-method raw slice so new methods can be appended losslessly)
        m_cnt, p = read_u30(data, p)
        self.methods = []
        for _ in range(m_cnt):
            ms = p
            pc, p = read_u30(data, p)
            _, p = read_u30(data, p)
            for _ in range(pc):
                _, p = read_u30(data, p)
            _, p = read_u30(data, p)
            flags = data[p]; p += 1
            if flags & 0x08:
                oc, p = read_u30(data, p)
                for _ in range(oc):
                    _, p = read_u30(data, p); p += 1
            if flags & 0x80:
                for _ in range(pc):
                    _, p = read_u30(data, p)
            self.methods.append(data[ms:p])
        # Metadata (raw slice)
        md_start = p
        md_cnt, p = read_u30(data, p)
        for _ in range(md_cnt):
            _, p = read_u30(data, p)
            ic, p = read_u30(data, p)
            for _ in range(ic):
                _, p = read_u30(data, p); _, p = read_u30(data, p)
        self.metadata_raw = data[md_start:p]

        # Instances (parsed so we can append slot traits to BaseChatWindow)
        cls_cnt, p = read_u30(data, p)
        self.instances = []
        for _ in range(cls_cnt):
            inst_start = p
            name_i, p = read_u30(data, p)
            super_i, p = read_u30(data, p)
            flags = data[p]; p += 1
            prot_ns = None
            if flags & 0x08:
                prot_ns, p = read_u30(data, p)
            ic, p = read_u30(data, p)
            ifaces = []
            for _ in range(ic):
                ii, p = read_u30(data, p); ifaces.append(ii)
            iinit, p = read_u30(data, p)
            header_raw = data[inst_start:p]
            traits, p = self._parse_traits(data, p)
            self.instances.append({
                "name_mn": name_i,
                "super_mn": super_i,
                "flags": flags,
                "iinit": iinit,
                "header_raw": header_raw,
                "traits": traits,  # list of dicts {name_mn, kind, attrs, raw, info}
            })

        # Classes + Scripts (raw slice)
        cs_start = p
        for _ in range(cls_cnt):
            _, p = read_u30(data, p)
            _, p = self._parse_traits(data, p)
        sc_cnt, p = read_u30(data, p)
        for _ in range(sc_cnt):
            _, p = read_u30(data, p)
            _, p = self._parse_traits(data, p)
        self.classes_and_scripts_raw = data[cs_start:p]

        # Method bodies (parsed so we can patch code & max_stack)
        mb_cnt, p = read_u30(data, p)
        self.bodies = []
        for _ in range(mb_cnt):
            mi, p = read_u30(data, p)
            ms, p = read_u30(data, p)
            lc, p = read_u30(data, p)
            isd, p = read_u30(data, p)
            msd, p = read_u30(data, p)
            clen, p = read_u30(data, p)
            code = data[p:p + clen]; p += clen
            tail_start = p
            ec, p = read_u30(data, p)
            for _ in range(ec):
                for _ in range(5):
                    _, p = read_u30(data, p)
            _, p = self._parse_traits(data, p)
            tail_raw = data[tail_start:p]
            self.bodies.append({
                "method": mi,
                "max_stack": ms,
                "local_count": lc,
                "init_scope_depth": isd,
                "max_scope_depth": msd,
                "code": code,
                "exc_count": ec,
                "tail_raw": tail_raw,
            })
        assert p == len(data), f"trailing bytes {len(data) - p}"

    def _parse_traits(self, data, p):
        tc, p = read_u30(data, p)
        traits = []
        for _ in range(tc):
            t_start = p
            nm, p = read_u30(data, p)
            tb = data[p]; p += 1
            kind = tb & 0x0F
            attrs = tb >> 4
            info = None
            if kind in (0, 6):
                sid, p = read_u30(data, p)
                tnm, p = read_u30(data, p)
                vi, p = read_u30(data, p)
                vk = None
                if vi != 0:
                    vk = data[p]; p += 1
                info = (sid, tnm, vi, vk)
            elif kind in (1, 2, 3):
                did, p = read_u30(data, p)
                mi, p = read_u30(data, p)
                info = (did, mi)
            elif kind in (4, 5):
                sid, p = read_u30(data, p)
                idx, p = read_u30(data, p)
                info = (sid, idx)
            else:
                raise ValueError(f"Unknown trait kind {kind}")
            if attrs & 0x04:
                mc, p = read_u30(data, p)
                for _ in range(mc):
                    _, p = read_u30(data, p)
            traits.append({
                "name_mn": nm,
                "kind": kind,
                "attrs": attrs,
                "info": info,
                "raw": data[t_start:p],
            })
        return traits, p

    # ---- Pool helpers ----
    def str_at(self, idx):
        if idx == 0:
            return ""
        return self.strings[idx - 1].decode("utf-8", errors="replace")

    def ns_at(self, idx):
        if idx == 0:
            return (0, "")
        k, ni = self.namespaces[idx - 1]
        return (k, self.str_at(ni))

    def mn_info(self, idx):
        if idx == 0:
            return None
        k, pl = self.multinames[idx - 1]
        if k in (0x07, 0x0D):
            ns_k, ns_s = self.ns_at(pl[0])
            return (k, ns_k, ns_s, self.str_at(pl[1]))
        return (k, pl)

    def ensure_int(self, v: int) -> int:
        for i, existing in enumerate(self.ints):
            if existing == v:
                return i + 1
        self.ints.append(v)
        return len(self.ints)

    def ensure_uint(self, v: int) -> int:
        v &= 0xFFFFFFFF
        for i, existing in enumerate(self.uints):
            if existing == v:
                return i + 1
        self.uints.append(v)
        return len(self.uints)

    def ensure_double(self, v: float) -> int:
        b = struct.pack("<d", float(v))
        for i, existing in enumerate(self.doubles):
            if existing == b:
                return i + 1
        self.doubles.append(b)
        return len(self.doubles)

    def ensure_string(self, s: str) -> int:
        b = s.encode("utf-8")
        for i, existing in enumerate(self.strings):
            if existing == b:
                return i + 1
        self.strings.append(b)
        return len(self.strings)

    def ensure_namespace(self, kind: int, name: str) -> int:
        ni = self.ensure_string(name)
        for i, (k, existing_ni) in enumerate(self.namespaces):
            if k == kind and existing_ni == ni:
                return i + 1
        self.namespaces.append((kind, ni))
        return len(self.namespaces)

    def ensure_qname(self, ns_kind: int, ns_name: str, name: str) -> int:
        ns_idx = self.ensure_namespace(ns_kind, ns_name)
        nm_idx = self.ensure_string(name)
        for i, (k, pl) in enumerate(self.multinames):
            if k == 0x07 and pl == (ns_idx, nm_idx):
                return i + 1
        self.multinames.append((0x07, (ns_idx, nm_idx)))
        return len(self.multinames)

    def find_qname_any_ns_kind(self, ns_name: str, name: str):
        for i, (k, pl) in enumerate(self.multinames):
            if k == 0x07:
                _, nss = self.ns_at(pl[0])
                if nss == ns_name and self.str_at(pl[1]) == name:
                    return i + 1
        return None

    def find_instance(self, ns_name: str, class_name: str):
        for inst in self.instances:
            mi = self.mn_info(inst["name_mn"])
            if mi and mi[0] == 0x07 and mi[2] == ns_name and mi[3] == class_name:
                return inst
        return None

    def find_method_idx(self, inst, method_name: str) -> int:
        for tr in inst["traits"]:
            if tr["kind"] in (1, 2, 3):
                mi = self.mn_info(tr["name_mn"])
                if mi and mi[0] == 0x07 and mi[3] == method_name:
                    return tr["info"][1]
        raise KeyError(f"method {method_name} not found")

    def find_body(self, method_idx: int):
        for b in self.bodies:
            if b["method"] == method_idx:
                return b
        raise KeyError(f"body for method {method_idx} not found")

    def add_public_bool_slot(self, inst, prop_name: str):
        return self.add_public_slot(inst, prop_name, "", "Boolean")

    def add_public_slot(self, inst, prop_name: str, type_ns: str, type_name: str):
        mn_prop = self.ensure_qname(0x16, "", prop_name)
        mn_type = self.ensure_qname(0x16, type_ns, type_name)
        # Trait_Slot: name_mn, kind=0 (attrs=0), slot_id=0, type_name=mn_type, vindex=0
        raw = write_u30(mn_prop) + b"\x00" + write_u30(0) + write_u30(mn_type) + write_u30(0)
        inst["traits"].append({
            "name_mn": mn_prop,
            "kind": 0,
            "attrs": 0,
            "info": (0, mn_type, 0, None),
            "raw": raw,
        })
        return mn_prop

    def add_instance_method(self, inst, prop_name: str, param_type_mns: list, return_type_mn: int,
                            max_stack: int, local_count: int, init_scope_depth: int, max_scope_depth: int,
                            code: bytes):
        m_info = bytearray()
        m_info += write_u30(len(param_type_mns))
        m_info += write_u30(return_type_mn)
        for pmn in param_type_mns:
            m_info += write_u30(pmn)
        m_info += write_u30(0)  # name = 0 (anonymous/derived from trait)
        m_info.append(0)        # flags = 0
        method_idx = len(self.methods)
        self.methods.append(bytes(m_info))

        mn_name = self.ensure_qname(0x16, "", prop_name)
        # Trait_Method: name_mn, kind=1 (attrs=0), disp_id=0, method=method_idx
        tr_raw = write_u30(mn_name) + b"\x01" + write_u30(0) + write_u30(method_idx)
        inst["traits"].append({
            "name_mn": mn_name,
            "kind": 1,
            "attrs": 0,
            "info": (0, method_idx),
            "raw": tr_raw,
        })
        self.bodies.append({
            "method": method_idx,
            "max_stack": max_stack,
            "local_count": local_count,
            "init_scope_depth": init_scope_depth,
            "max_scope_depth": max_scope_depth,
            "code": code,
            "exc_count": 0,
            "tail_raw": b"\x00\x00",
        })
        return mn_name, method_idx

    def to_bytes(self) -> bytes:
        out = bytearray()
        out += struct.pack("<HH", self.minor, self.major)

        # ints
        out += write_u30(len(self.ints) + 1 if self.ints else self.ints_cnt_raw)
        for v in self.ints:
            out += write_s32(v)
        # uints
        out += write_u30(len(self.uints) + 1 if self.uints else self.uints_cnt_raw)
        for v in self.uints:
            out += write_u30(v)
        # doubles
        out += write_u30(len(self.doubles) + 1 if self.doubles else self.doubles_cnt_raw)
        for d in self.doubles:
            out += d
        # strings
        out += write_u30(len(self.strings) + 1 if self.strings else self.strings_cnt_raw)
        for s in self.strings:
            out += write_u30(len(s)) + s
        # namespaces
        out += write_u30(len(self.namespaces) + 1 if self.namespaces else self.namespaces_cnt_raw)
        for k, ni in self.namespaces:
            out.append(k)
            out += write_u30(ni)
        # ns_sets
        out += write_u30(len(self.ns_sets) + 1 if self.ns_sets else self.ns_sets_cnt_raw)
        for items in self.ns_sets:
            out += write_u30(len(items))
            for ni in items:
                out += write_u30(ni)
        # multinames
        out += write_u30(len(self.multinames) + 1 if self.multinames else self.multinames_cnt_raw)
        for k, pl in self.multinames:
            out.append(k)
            if k in (0x07, 0x0D):
                out += write_u30(pl[0]) + write_u30(pl[1])
            elif k in (0x0F, 0x10):
                out += write_u30(pl[0])
            elif k in (0x11, 0x12):
                pass
            elif k in (0x09, 0x0E):
                out += write_u30(pl[0]) + write_u30(pl[1])
            elif k in (0x1B, 0x1C):
                out += write_u30(pl[0])
            elif k == 0x1D:
                out += write_u30(pl[0]) + write_u30(len(pl[1]))
                for pm in pl[1]:
                    out += write_u30(pm)

        out += write_u30(len(self.methods))
        for m in self.methods:
            out += m
        out += self.metadata_raw

        # instances
        out += write_u30(len(self.instances))
        for inst in self.instances:
            out += inst["header_raw"]
            out += write_u30(len(inst["traits"]))
            for tr in inst["traits"]:
                out += tr["raw"]

        out += self.classes_and_scripts_raw

        # method bodies
        out += write_u30(len(self.bodies))
        for b in self.bodies:
            out += write_u30(b["method"])
            out += write_u30(b["max_stack"])
            out += write_u30(b["local_count"])
            out += write_u30(b["init_scope_depth"])
            out += write_u30(b["max_scope_depth"])
            out += write_u30(len(b["code"]))
            out += b["code"]
            out += b["tail_raw"]

        return bytes(out)


# ---------------------------------------------------------------------------
# AVM2 Bytecode scanner / assembler helpers
# ---------------------------------------------------------------------------
BRANCH_OPS = set(range(0x0C, 0x1B))  # ifnlt..ifstrictne + jump

def step_avm2_insn(code: bytes, p: int):
    """Return (op, next_p, branch_targets_list)."""
    start = p
    op = code[p]; p += 1
    targets = []
    if op in BRANCH_OPS:
        d, p = read_s24(code, p)
        targets.append(p + d)
    elif op == 0x1B:  # lookupswitch
        d, p = read_s24(code, p)
        targets.append(start + d)
        cnt, p = read_u30(code, p)
        for _ in range(cnt + 1):
            cd, p = read_s24(code, p)
            targets.append(start + cd)
    elif op in (0x24, 0xF2):  # pushbyte, bkptline? (actually 0xF2 is u30)
        if op == 0x24:
            p += 1
        else:
            _, p = read_u30(code, p)
    elif op in (0x04,0x05,0x06,0x08,0x25,0x2C,0x2D,0x2E,0x2F,0x31,0x32,
                0x40,0x41,0x42,0x49,0x53,0x55,0x56,0x58,0x59,0x5A,0x5B,0x5C,
                0x5D,0x5E,0x5F,0x60,0x61,0x62,0x63,0x65,0x66,0x68,0x6A,0x6C,0x6D,
                0x6E,0x6F,0x80,0x86,0x92,0x94,0xB2,0xC2,0xC3,0xF0,0xF1):
        _, p = read_u30(code, p)
    elif op in (0x43,0x44,0x45,0x46,0x4A,0x4B,0x4C,0x4E,0x4F):
        _, p = read_u30(code, p)
        _, p = read_u30(code, p)
    elif op == 0xEF:  # debug
        p += 1; _, p = read_u30(code, p); p += 1; _, p = read_u30(code, p)
    elif op in (0x02,0x03,0x09,0x1C,0x1D,0x1E,0x1F,0x20,0x21,0x23,0x26,0x27,0x28,
                0x29,0x2A,0x2B,0x30,0x47,0x48,0x57,0x64,0x70,0x71,0x72,0x73,0x74,
                0x75,0x76,0x77,0x78,0x82,0x85,0x87,0x89,0x90,0x91,0x93,0x95,0x96,
                0x97,0xA0,0xA1,0xA2,0xA3,0xA4,0xA5,0xA6,0xA7,0xA8,0xA9,0xAA,0xAB,
                0xAC,0xAD,0xAE,0xAF,0xB0,0xB1,0xB3,0xB4,0xC0,0xC1,0xC4,0xC5,0xC6,
                0xC7,0xD0,0xD1,0xD2,0xD3,0xD4,0xD5,0xD6,0xD7):
        pass
    else:
        raise ValueError(f"Unhandled AVM2 opcode 0x{op:02x} at {start}")
    return op, p, targets


def insert_avm2_block(code: bytes, insert_pos: int, payload: bytes) -> bytes:
    """Insert `payload` inline at instruction boundary `insert_pos`, relocating any crossing s24 branches."""
    delta = len(payload)
    out = bytearray(code)
    p = 0
    seen_insert = False
    while p < len(code):
        if p == insert_pos:
            seen_insert = True
        op, nxt, targets = step_avm2_insn(code, p)
        if op in BRANCH_OPS:
            t = targets[0]
            # Branches strictly before insert_pos jumping to >= insert_pos (except landing AT insert_pos?
            # Wait: a branch jumping TO insert_pos wants to enter our inserted block, so only shift if t > insert_pos!)
            # Branches strictly after insert_pos jumping to < insert_pos shift backward by -delta.
            if p < insert_pos and t > insert_pos:
                old_d, _ = read_s24(code, p + 1)
                out[p + 1 : p + 4] = write_s24(old_d + delta)
            elif p >= insert_pos and t < insert_pos:
                old_d, _ = read_s24(code, p + 1)
                out[p + 1 : p + 4] = write_s24(old_d - delta)
        elif op == 0x1B:
            raise ValueError("insert_avm2_block does not relocate lookupswitch")
        p = nxt
    assert seen_insert, f"insert_pos {insert_pos} is not an instruction boundary"
    return bytes(out[:insert_pos]) + payload + bytes(out[insert_pos:])


def verify_avm2_cfg(code: bytes, label: str):
    """Verify every branch target lands on an instruction boundary AND every backward jump targets op_label (0x09)."""
    p = 0
    op_at = {}
    branches = []
    while p < len(code):
        op, nxt, targets = step_avm2_insn(code, p)
        op_at[p] = op
        for t in targets:
            branches.append((p, op, t))
        p = nxt
    assert p == len(code), f"{label}: bytecode misaligned at end ({p} != {len(code)})"
    for src, op, dst in branches:
        assert dst in op_at, f"{label}: branch at {src} (0x{op:02x}) targets non-instruction {dst}"
        if dst <= src:
            assert op_at[dst] == 0x09, f"{label}: backward branch {src} -> {dst} targets 0x{op_at[dst]:02x}, not label (0x09)!"


def find_prologue_insert_point(code: bytes) -> int:
    """Find offset right after getlocal_0; pushscope (and any immediately following debug ops)."""
    p = 0
    seen_pushscope = False
    while p < len(code):
        op, nxt, _ = step_avm2_insn(code, p)
        if not seen_pushscope:
            if op == 0x30:  # pushscope
                seen_pushscope = True
                p = nxt
                continue
            p = nxt
            continue
        # After pushscope: skip any leading debug / debugline / debugfile
        if op in (0xEF, 0xF0, 0xF1):
            p = nxt
            continue
        insert_pos = p
        # Verify NO branch in the tail jumps before insert_pos!
        scan = insert_pos
        while scan < len(code):
            _, scan, targets = step_avm2_insn(code, scan)
            for t in targets:
                assert t >= insert_pos, f"Branch target {t} < insert_pos {insert_pos}"
        return insert_pos
    raise ValueError("pushscope not found")


class Avm2Asm:
    def __init__(self):
        self.buf = bytearray()
        self.labels = {}
        self.fixups = []

    def label(self, name):
        assert name not in self.labels
        self.labels[name] = len(self.buf)

    def raw(self, b: bytes):
        self.buf.extend(b)

    def op(self, opcode: int, *u30s):
        self.buf.append(opcode)
        for v in u30s:
            self.buf.extend(write_u30(v))

    def pushbyte(self, b: int):
        self.buf.append(0x24)
        self.buf.append(b & 0xFF)

    def pushshort(self, v: int):
        self.buf.append(0x25)
        self.buf.extend(write_u30(v))

    def branch(self, opcode: int, label_name: str):
        self.buf.append(opcode)
        self.fixups.append((len(self.buf), label_name))
        self.buf.extend(b"\x00\x00\x00")

    def finish(self) -> bytes:
        for pos, name in self.fixups:
            delta = self.labels[name] - (pos + 3)
            self.buf[pos:pos + 3] = write_s24(delta)
        return bytes(self.buf)


# ---------------------------------------------------------------------------
# Patchers for BaseChatWindow and GameChatWindow
# ---------------------------------------------------------------------------
def patch_base_chat_window(abc: ABCFile):
    inst = abc.find_instance("maxis.chat.windows", "BaseChatWindow")
    assert inst is not None, "BaseChatWindow not found"

    # 1. Add two public Boolean slot traits: m_dgPractice, m_dgFocusProbed
    mn_practice = abc.add_public_bool_slot(inst, "m_dgPractice")
    abc.add_public_bool_slot(inst, "m_dgFocusProbed")

    # 2. Patch ProcessCommand
    mi = abc.find_method_idx(inst, "ProcessCommand")
    body = abc.find_body(mi)
    assert body["exc_count"] == 0
    code = bytearray(body["code"])
    orig_pc_len = len(code)

    # Locate traits on BaseChatWindow
    mn_not_found = None
    mn_get_alias = None
    for tr in inst["traits"]:
        if tr["kind"] in (1, 2, 3):
            mi_tr = abc.mn_info(tr["name_mn"])
            if mi_tr and mi_tr[0] == 0x07:
                if mi_tr[3] == "_OnCommandNotFound":
                    mn_not_found = tr["name_mn"]
                elif mi_tr[3] == "GetCommandNameForAlias":
                    mn_get_alias = tr["name_mn"]
    assert mn_not_found is not None, "_OnCommandNotFound trait missing on BaseChatWindow"
    assert mn_get_alias is not None, "GetCommandNameForAlias trait missing on BaseChatWindow"

    block_start = None
    block_len = None
    alias_start = None
    alias_end = None
    p = 0
    insns = []
    while p < len(code):
        op, nxt, targets = step_avm2_insn(code, p)
        insns.append((p, op, nxt, targets))
        p = nxt

    # Locate `getlocal_0 (0xD0); getlocal_3 (0xD3); callproperty GetCommandNameForAlias 1; coerce_s (0x85); setlocal_3 (0xD7)`
    for i in range(len(insns) - 4):
        if (insns[i][1] == 0xD0 and
            insns[i + 1][1] == 0xD3 and
            insns[i + 2][1] == 0x46 and
            insns[i + 3][1] == 0x85 and
            insns[i + 4][1] == 0xD7):
            mn_idx, _ = read_u30(code, insns[i + 2][0] + 1)
            if mn_idx == mn_get_alias:
                alias_start = insns[i][0]
                alias_end = insns[i + 4][2]
                break
    assert alias_start is not None, "Could not locate GetCommandNameForAlias block in ProcessCommand"
    orig_alias_block = bytes(code[alias_start:alias_end])
    assert len(orig_alias_block) >= 4

    for i in range(len(insns) - 1):
        off0, op0, nxt0, _ = insns[i]
        off1, op1, nxt1, t1 = insns[i + 1]
        if op0 == 0x20 and op1 == 0x14:  # pushnull; ifne -> skip_target
            skip_target = t1[0]
            cand_start = nxt1
            cand_end = skip_target
            cand = bytes(code[cand_start:cand_end])
            # Check that cand ends with pushtrue (0x26); returnvalue (0x48)
            if len(cand) >= 4 and cand[-2:] == b"\x26\x48":
                # Check it invokes _OnCommandNotFound
                q = cand_start
                found_nf = False
                while q < cand_end:
                    cop, cnxt, _ = step_avm2_insn(code, q)
                    if cop in (0x46, 0x4F):
                        mn_idx, _ = read_u30(code, q + 1)
                        if mn_idx == mn_not_found:
                            found_nf = True
                            break
                    q = cnxt
                if found_nf:
                    block_start = cand_start
                    block_len = cand_end - cand_start
                    break

    assert block_start is not None, "Could not locate _OnCommandNotFound block in ProcessCommand"
    orig_not_found = bytes(code[block_start : block_start + block_len])

    # Extract MultinameL (array index) directly from orig_not_found: `getlocal_2 (0xD2); pushbyte 0 (0x24 0x00); getproperty (0x66) <mn_arr>`
    mn_arr = None
    q = 0
    while q < len(orig_not_found):
        cop, cnxt, _ = step_avm2_insn(orig_not_found, q)
        if cop == 0x66:
            mn_arr, _ = read_u30(orig_not_found, q + 1)
            break
        q = cnxt
    assert mn_arr is not None, "Could not extract array MultinameL from ProcessCommand"

    # Resolve all multinames and strings needed
    mn_gamechat = abc.find_qname_any_ns_kind("maxis.chat.windows", "GameChatWindow")
    if mn_gamechat is None:
        mn_gamechat = abc.ensure_qname(0x16, "maxis.chat.windows", "GameChatWindow")
    mn_tolower = abc.find_qname_any_ns_kind("http://adobe.com/AS3/2006/builtin", "toLowerCase")
    assert mn_tolower is not None, "toLowerCase QName missing"
    mn_length = abc.find_qname_any_ns_kind("", "length")
    assert mn_length is not None, "length QName missing"
    mn_parseint = abc.find_qname_any_ns_kind("", "parseInt")
    if mn_parseint is None:
        mn_parseint = abc.ensure_qname(0x16, "", "parseInt")
    mn_ei = abc.find_qname_any_ns_kind("flash.external", "ExternalInterface")
    assert mn_ei is not None, "ExternalInterface QName missing"
    mn_call = abc.find_qname_any_ns_kind("", "call")
    if mn_call is None:
        mn_call = abc.ensure_qname(0x16, "", "call")
    mn_append = abc.find_qname_any_ns_kind("", "AppendMessage")
    assert mn_append is not None, "AppendMessage QName missing"
    mn_stage = abc.find_qname_any_ns_kind("", "stage")
    if mn_stage is None:
        mn_stage = abc.ensure_qname(0x16, "", "stage")
    mn_getchild = abc.find_qname_any_ns_kind("", "getChildByName")
    if mn_getchild is None:
        mn_getchild = abc.ensure_qname(0x16, "", "getChildByName")
    mn_curvim = abc.find_qname_any_ns_kind("", "curVim")
    if mn_curvim is None:
        mn_curvim = abc.ensure_qname(0x16, "", "curVim")

    s_level       = abc.ensure_string("level")
    s_lvl         = abc.ensure_string("lvl")
    s_bots        = abc.ensure_string("bots")
    s_bot         = abc.ensure_string("bot")
    s_botlevel    = abc.ensure_string("botlevel")
    s_botlvl      = abc.ensure_string("botlvl")
    s_respawn     = abc.ensure_string("respawn")
    s_revive      = abc.ensure_string("revive")
    s_cdoff1      = abc.ensure_string("cooldownsoff")
    s_cdoff2      = abc.ensure_string("cooldownoff")
    s_cdoff3      = abc.ensure_string("cdsoff")
    s_cdoff4      = abc.ensure_string("cdoff")
    s_cdon1       = abc.ensure_string("cooldownson")
    s_cdon2       = abc.ensure_string("cooldownon")
    s_cdon3       = abc.ensure_string("cdson")
    s_cdon4       = abc.ensure_string("cdon")
    s_vim         = abc.ensure_string("vim")
    s_pause       = abc.ensure_string("pause")
    s_stop        = abc.ensure_string("stop")
    s_s           = abc.ensure_string("s")
    s_unpause     = abc.ensure_string("unpause")
    s_resume      = abc.ensure_string("resume")
    s_slash       = abc.ensure_string("/")
    s_empty       = abc.ensure_string("")
    s_sendemote   = abc.ensure_string("MaxisChat.SendEmote")
    s_sendgame    = abc.ensure_string("MaxisChat.EXSendMessageToGame")
    s_lvl_set     = abc.ensure_string("Level set to ")
    s_lvl_use     = abc.ensure_string("Usage: /level <1-20> or /level bots <1-20>")
    s_blvl_set    = abc.ensure_string("All bots set to level ")
    s_blvl_use    = abc.ensure_string("Usage: /level bots <1-20>")
    s_respawn_msg = abc.ensure_string("Respawning...")
    s_cdoff_msg   = abc.ensure_string("Cooldowns disabled.")
    s_cdon_msg    = abc.ensure_string("Cooldowns enabled.")
    s_granted     = abc.ensure_string("Granted ")
    s_vim_suf     = abc.ensure_string(" Vim")
    s_vim_cap_suf = abc.ensure_string(" Vim (maximum 1,000,000 reached).")
    s_vim_max     = abc.ensure_string("You have already reached the maximum Vim (1,000,000).")
    s_vim_use     = abc.ensure_string("Usage: /vim <1-1000000>")
    s_pingbus     = abc.ensure_string("__dgPingBus")

    r_cmd = max(body["local_count"], 6)
    r_arg = r_cmd + 1
    r_cur = r_arg + 1

    # Assemble appended handlers (strictly forward-only control flow, ZERO backward jumps):
    #   [0 .. not_found_end]: Practice-only commands + orig_not_found
    a = Avm2Asm()
    # Gate 1: this is GameChatWindow
    a.op(0xD0)                      # getlocal_0
    a.op(0x60, mn_gamechat)         # getlex GameChatWindow
    a.op(0xB3)                      # istypelate
    a.branch(0x12, "not_found")     # iffalse not_found
    # Gate 2: this.m_dgPractice == true (confirmed by host in Practice mode only!)
    a.op(0xD0)                      # getlocal_0
    a.op(0x66, mn_practice)         # getproperty m_dgPractice
    a.branch(0x12, "not_found")     # iffalse not_found

    # r_cmd = String(toks[0]).toLowerCase()
    a.op(0xD2)                      # getlocal_2
    a.pushbyte(0)
    a.op(0x66, mn_arr)              # getproperty MultinameL
    a.op(0x85)                      # coerce_s
    a.op(0x46, mn_tolower, 0)       # callproperty toLowerCase(), 0
    a.op(0x85)                      # coerce_s
    a.op(0x63, r_cmd)               # setlocal r_cmd

    # Dispatch strictly forward
    a.op(0x62, r_cmd); a.op(0x2C, s_vim);      a.branch(0x13, "do_vim")
    a.op(0x62, r_cmd); a.op(0x2C, s_respawn);  a.branch(0x13, "do_respawn")
    a.op(0x62, r_cmd); a.op(0x2C, s_revive);   a.branch(0x13, "do_respawn")
    a.op(0x62, r_cmd); a.op(0x2C, s_cdoff1);   a.branch(0x13, "do_cdoff")
    a.op(0x62, r_cmd); a.op(0x2C, s_cdoff2);   a.branch(0x13, "do_cdoff")
    a.op(0x62, r_cmd); a.op(0x2C, s_cdoff3);   a.branch(0x13, "do_cdoff")
    a.op(0x62, r_cmd); a.op(0x2C, s_cdoff4);   a.branch(0x13, "do_cdoff")
    a.op(0x62, r_cmd); a.op(0x2C, s_cdon1);    a.branch(0x13, "do_cdon")
    a.op(0x62, r_cmd); a.op(0x2C, s_cdon2);    a.branch(0x13, "do_cdon")
    a.op(0x62, r_cmd); a.op(0x2C, s_cdon3);    a.branch(0x13, "do_cdon")
    a.op(0x62, r_cmd); a.op(0x2C, s_cdon4);    a.branch(0x13, "do_cdon")
    a.op(0x62, r_cmd); a.op(0x2C, s_bots);     a.branch(0x13, "do_bots")
    a.op(0x62, r_cmd); a.op(0x2C, s_bot);      a.branch(0x13, "do_bots")
    a.op(0x62, r_cmd); a.op(0x2C, s_botlevel); a.branch(0x13, "do_botlevel")
    a.op(0x62, r_cmd); a.op(0x2C, s_botlvl);   a.branch(0x13, "do_botlevel")
    a.op(0x62, r_cmd); a.op(0x2C, s_level);    a.branch(0x13, "do_level")
    a.op(0x62, r_cmd); a.op(0x2C, s_lvl);      a.branch(0x13, "do_level")
    a.branch(0x10, "not_found")

    # --- /vim <1-1000000> (live cap 1,000,000; white-text notice when already at max) ---
    a.label("do_vim")
    a.op(0xD2)                      # getlocal_2
    a.op(0x66, mn_length)           # getproperty length
    a.pushbyte(2)
    a.branch(0x15, "vim_usage")     # iflt vim_usage
    a.op(0x5D, mn_parseint)         # findpropstrict parseInt
    a.op(0xD2)                      # getlocal_2
    a.pushbyte(1)
    a.op(0x66, mn_arr)
    a.pushbyte(10)
    a.op(0x46, mn_parseint, 2)      # callproperty parseInt(toks[1], 10)
    a.op(0x73)                      # convert_i
    a.op(0x63, 5)                   # setlocal 5 (requested amount)
    a.op(0x62, 5)                   # getlocal 5
    a.pushbyte(1)
    a.branch(0x15, "vim_usage")     # iflt vim_usage

    # Read current live Vim from this.stage.getChildByName("__dgPingBus").curVim (default -1)
    a.pushbyte(-1)
    a.op(0x63, r_cur)
    a.op(0xD0)                      # getlocal_0 (this)
    a.op(0x66, mn_stage)            # stage
    a.op(0x2A); a.op(0x20); a.branch(0x13, "vim_bus_pop") # if (stage == null) goto vim_bus_pop
    a.op(0x2C, s_pingbus)
    a.op(0x46, mn_getchild, 1)      # stage.getChildByName("__dgPingBus")
    a.op(0x2A); a.op(0x20); a.branch(0x13, "vim_bus_pop") # if (bus == null) goto vim_bus_pop
    a.op(0x66, mn_curvim)           # bus.curVim
    a.op(0x2A); a.op(0x20); a.branch(0x13, "vim_bus_pop") # if (curVim == null/undefined) goto vim_bus_pop
    a.op(0x73)                      # convert_i
    a.op(0x63, r_cur)               # setlocal r_cur
    a.branch(0x10, "vim_got_cur")
    a.label("vim_bus_pop")
    a.op(0x29)                      # pop leftover null/bus/stage

    a.label("vim_got_cur")
    # If player already has >= 1,000,000 live Vim, print white-text max notice and do not send emote
    a.op(0x62, r_cur)
    a.pushshort(1000); a.pushshort(1000); a.op(0xC7)      # 1000000
    a.branch(0x18, "vim_at_max")                          # ifge vim_at_max

    # Clamp single request to <= 1,000,000
    a.op(0x62, 5)
    a.pushshort(1000); a.pushshort(1000); a.op(0xC7)      # 1000000
    a.branch(0x16, "vim_amt_ok")                          # ifle vim_amt_ok
    a.pushshort(1000); a.pushshort(1000); a.op(0xC7)      # 1000000
    a.op(0x63, 5)

    a.label("vim_amt_ok")
    a.op(0x62, r_cur)
    a.pushbyte(0)
    a.branch(0x15, "vim_send_norm")                       # if r_cur < 0 -> unknown, send normal
    a.op(0x62, r_cur)
    a.op(0x62, 5)
    a.op(0xC5)                                            # r_cur + amount
    a.pushshort(1000); a.pushshort(1000); a.op(0xC7)      # 1000000
    a.branch(0x16, "vim_send_norm")                       # if r_cur + amount <= 1000000 -> send normal

    # Clamp to remaining headroom (1000000 - r_cur)
    a.pushshort(1000); a.pushshort(1000); a.op(0xC7)      # 1000000
    a.op(0x62, r_cur)
    a.op(0xC6)                                            # subtract_i
    a.op(0x63, 5)                                         # setlocal 5
    a.op(0x60, mn_ei)
    a.op(0x2C, s_sendemote)
    a.pushshort(1000); a.pushbyte(100); a.op(0xC7)        # 100000
    a.op(0x62, 5); a.op(0xC5); a.op(0x73)
    a.op(0x4F, mn_call, 2)
    a.op(0xD0); a.op(0x20); a.op(0x20)
    a.op(0x2C, s_granted); a.op(0x62, 5); a.op(0xA0); a.op(0x2C, s_vim_cap_suf); a.op(0xA0)
    a.op(0x4F, mn_append, 3)
    a.op(0x26); a.op(0x48)

    a.label("vim_send_norm")
    a.op(0x60, mn_ei)               # getlex ExternalInterface
    a.op(0x2C, s_sendemote)         # pushstring "MaxisChat.SendEmote"
    a.pushshort(1000)
    a.pushbyte(100)
    a.op(0xC7)                      # multiply_i (100000)
    a.op(0x62, 5)
    a.op(0xC5)                      # add_i
    a.op(0x73)                      # convert_i
    a.op(0x4F, mn_call, 2)          # callpropvoid call, 2
    a.op(0xD0)                      # getlocal_0
    a.op(0x20)                      # pushnull
    a.op(0x20)                      # pushnull
    a.op(0x2C, s_granted)           # "Granted "
    a.op(0x62, 5)
    a.op(0xA0)                      # add
    a.op(0x2C, s_vim_suf)           # " Vim"
    a.op(0xA0)                      # add
    a.op(0x4F, mn_append, 3)        # callpropvoid AppendMessage, 3
    a.op(0x26)                      # pushtrue
    a.op(0x48)                      # returnvalue

    a.label("vim_at_max")
    a.op(0xD0)
    a.op(0x20)
    a.op(0x20)
    a.op(0x2C, s_vim_max)
    a.op(0x4F, mn_append, 3)
    a.op(0x26)
    a.op(0x48)

    a.label("vim_usage")
    a.op(0xD0)
    a.op(0x20)
    a.op(0x20)
    a.op(0x2C, s_vim_use)
    a.op(0x4F, mn_append, 3)
    a.op(0x26)
    a.op(0x48)

    # --- /respawn ---
    a.label("do_respawn")
    a.op(0x60, mn_ei)
    a.op(0x2C, s_sendemote)
    a.pushshort(1041)
    a.op(0x4F, mn_call, 2)
    a.op(0xD0); a.op(0x20); a.op(0x20); a.op(0x2C, s_respawn_msg); a.op(0x4F, mn_append, 3)
    a.op(0x26); a.op(0x48)

    # --- /cooldownsoff /cooldownoff /cdsoff /cdoff ---
    a.label("do_cdoff")
    a.op(0x60, mn_ei)
    a.op(0x2C, s_sendemote)
    a.pushshort(1042)
    a.op(0x4F, mn_call, 2)
    a.op(0xD0); a.op(0x20); a.op(0x20); a.op(0x2C, s_cdoff_msg); a.op(0x4F, mn_append, 3)
    a.op(0x26); a.op(0x48)

    # --- /cooldownson /cooldownon /cdson /cdon ---
    a.label("do_cdon")
    a.op(0x60, mn_ei)
    a.op(0x2C, s_sendemote)
    a.pushshort(1043)
    a.op(0x4F, mn_call, 2)
    a.op(0xD0); a.op(0x20); a.op(0x20); a.op(0x2C, s_cdon_msg); a.op(0x4F, mn_append, 3)
    a.op(0x26); a.op(0x48)

    # --- /bots level <1-20> or /bots lvl <1-20> ---
    a.label("do_bots")
    a.op(0xD2); a.op(0x66, mn_length); a.pushbyte(3); a.branch(0x15, "botlevel_usage")
    a.op(0xD2); a.pushbyte(1); a.op(0x66, mn_arr); a.op(0x85); a.op(0x46, mn_tolower, 0); a.op(0x85); a.op(0x63, r_arg)
    a.op(0x62, r_arg); a.op(0x2C, s_level); a.branch(0x13, "bots_parse_t2")
    a.op(0x62, r_arg); a.op(0x2C, s_lvl);   a.branch(0x14, "botlevel_usage")
    a.label("bots_parse_t2")
    a.op(0x5D, mn_parseint); a.op(0xD2); a.pushbyte(2); a.op(0x66, mn_arr); a.pushbyte(10); a.op(0x46, mn_parseint, 2)
    a.op(0x73); a.op(0x63, 5)
    a.branch(0x10, "botlevel_send")

    # --- /botlevel <1-20> or /botlvl <1-20> ---
    a.label("do_botlevel")
    a.op(0xD2); a.op(0x66, mn_length); a.pushbyte(2); a.branch(0x15, "botlevel_usage")
    a.op(0x5D, mn_parseint); a.op(0xD2); a.pushbyte(1); a.op(0x66, mn_arr); a.pushbyte(10); a.op(0x46, mn_parseint, 2)
    a.op(0x73); a.op(0x63, 5)
    a.branch(0x10, "botlevel_send")

    # --- /level <1-20>, /level bots <1-20>, /level <1-20> bots (and /lvl aliases) ---
    a.label("do_level")
    a.op(0xD2); a.op(0x66, mn_length); a.pushbyte(2); a.branch(0x15, "level_usage")
    # Check if toks[1] == "bots" or "bot"
    a.op(0xD2); a.pushbyte(1); a.op(0x66, mn_arr); a.op(0x85); a.op(0x46, mn_tolower, 0); a.op(0x85); a.op(0x63, r_arg)
    a.op(0x62, r_arg); a.op(0x2C, s_bots); a.branch(0x13, "level_bots_arg2")
    a.op(0x62, r_arg); a.op(0x2C, s_bot);  a.branch(0x13, "level_bots_arg2")
    # Otherwise parse toks[1] as level
    a.op(0x5D, mn_parseint); a.op(0xD2); a.pushbyte(1); a.op(0x66, mn_arr); a.pushbyte(10); a.op(0x46, mn_parseint, 2)
    a.op(0x73); a.op(0x63, 5)
    # Check if toks.length >= 3 && (toks[2] == "bots" || "bot") -> /level <1-20> bots
    a.op(0xD2); a.op(0x66, mn_length); a.pushbyte(3); a.branch(0x15, "level_self")
    a.op(0xD2); a.pushbyte(2); a.op(0x66, mn_arr); a.op(0x85); a.op(0x46, mn_tolower, 0); a.op(0x85); a.op(0x63, r_arg)
    a.op(0x62, r_arg); a.op(0x2C, s_bots); a.branch(0x13, "botlevel_send")
    a.op(0x62, r_arg); a.op(0x2C, s_bot);  a.branch(0x13, "botlevel_send")

    a.label("level_self")
    a.op(0x62, 5); a.pushbyte(1);  a.branch(0x15, "level_usage")
    a.op(0x62, 5); a.pushbyte(20); a.branch(0x17, "level_usage")
    a.op(0x60, mn_ei)
    a.op(0x2C, s_sendemote)
    a.pushshort(1000)
    a.op(0x62, 5)
    a.op(0xC5)                      # add_i (1001..1020)
    a.op(0x73)                      # convert_i
    a.op(0x4F, mn_call, 2)
    a.op(0xD0); a.op(0x20); a.op(0x20)
    a.op(0x2C, s_lvl_set); a.op(0x62, 5); a.op(0xA0)
    a.op(0x4F, mn_append, 3)
    a.op(0x26); a.op(0x48)

    a.label("level_bots_arg2")
    a.op(0xD2); a.op(0x66, mn_length); a.pushbyte(3); a.branch(0x15, "botlevel_usage")
    a.op(0x5D, mn_parseint); a.op(0xD2); a.pushbyte(2); a.op(0x66, mn_arr); a.pushbyte(10); a.op(0x46, mn_parseint, 2)
    a.op(0x73); a.op(0x63, 5)

    # --- Shared bot level validate & send (1021..1040) ---
    a.label("botlevel_send")
    a.op(0x62, 5); a.pushbyte(1);  a.branch(0x15, "botlevel_usage")
    a.op(0x62, 5); a.pushbyte(20); a.branch(0x17, "botlevel_usage")
    a.op(0x60, mn_ei)
    a.op(0x2C, s_sendemote)
    a.pushshort(1020)
    a.op(0x62, 5)
    a.op(0xC5)                      # add_i (1021..1040)
    a.op(0x73)                      # convert_i
    a.op(0x4F, mn_call, 2)
    a.op(0xD0); a.op(0x20); a.op(0x20)
    a.op(0x2C, s_blvl_set); a.op(0x62, 5); a.op(0xA0)
    a.op(0x4F, mn_append, 3)
    a.op(0x26); a.op(0x48)

    a.label("botlevel_usage")
    a.op(0xD0); a.op(0x20); a.op(0x20); a.op(0x2C, s_blvl_use); a.op(0x4F, mn_append, 3)
    a.op(0x26); a.op(0x48)

    a.label("level_usage")
    a.op(0xD0); a.op(0x20); a.op(0x20); a.op(0x2C, s_lvl_use); a.op(0x4F, mn_append, 3)
    a.op(0x26); a.op(0x48)

    # --- Original _OnCommandNotFound fallthrough ---
    a.label("not_found")
    a.raw(orig_not_found)

    appended = bytearray(a.finish())

    # Patch original _OnCommandNotFound block in-place -> forward jump to orig_pc_len
    jmp_delta = orig_pc_len - (block_start + 4)
    patch_stub = b"\x10" + write_s24(jmp_delta) + (b"\x02" * (block_len - 4))
    assert len(patch_stub) == block_len
    code[block_start : block_start + block_len] = patch_stub
    new_code = bytes(code) + bytes(appended)

    # --- Pre-alias /pause, /stop, /s, /unpause, /resume handler (GameChatWindow only, NO /p!) ---
    # Inserted INLINE right BEFORE GetCommandNameForAlias (strictly forward-only control flow, ZERO backward jumps,
    # compatible with Scaleform GFx AS3 single-pass Tracer!).
    # If `/s <playerName>` has a non-empty argument, falls straight through to original GetCommandNameForAlias -> block!
    pa = Avm2Asm()
    pa.op(0xD0)                      # getlocal_0
    pa.op(0x60, mn_gamechat)         # getlex GameChatWindow
    pa.op(0xB3)                      # istypelate
    pa.branch(0x12, "pause_done")    # iffalse pause_done
    pa.op(0xD3)                      # getlocal_3 (parts[0])
    pa.op(0x85)                      # coerce_s
    pa.op(0x46, mn_tolower, 0)       # callproperty toLowerCase(), 0 -> [cmdLow]
    pa.op(0x2A); pa.op(0x2C, s_pause);   pa.branch(0x13, "pause_send")
    pa.op(0x2A); pa.op(0x2C, s_stop);    pa.branch(0x13, "pause_send")
    pa.op(0x2A); pa.op(0x2C, s_unpause); pa.branch(0x13, "pause_send")
    pa.op(0x2A); pa.op(0x2C, s_resume);  pa.branch(0x13, "pause_send")
    pa.op(0x2A); pa.op(0x2C, s_s);       pa.branch(0x13, "pause_check_s")
    pa.op(0x29)                      # pop cmdLow
    pa.branch(0x10, "pause_done")

    # `/s`: allow if parts.length == 1, or (parts.length == 2 && parts[1] == "")
    pa.label("pause_check_s")        # stack: [cmdLow]
    pa.op(0xD2)                      # getlocal_2 (parts)
    pa.op(0x66, mn_length)           # parts.length
    pa.pushbyte(1)
    pa.branch(0x13, "pause_send")    # ifeq pause_send
    pa.op(0xD2)
    pa.op(0x66, mn_length)
    pa.pushbyte(2)
    pa.branch(0x14, "pause_pop_done")# ifne pause_pop_done
    pa.op(0xD2)
    pa.pushbyte(1)
    pa.op(0x66, mn_arr)              # parts[1]
    pa.op(0x2C, s_empty)
    pa.branch(0x13, "pause_send")    # ifeq pause_send
    pa.label("pause_pop_done")
    pa.op(0x29)                      # pop cmdLow
    pa.branch(0x10, "pause_done")

    # Send "/" + cmdLow to game chat via ExternalInterface.call("MaxisChat.EXSendMessageToGame", "/" + cmdLow)
    pa.label("pause_send")           # stack: [cmdLow]
    pa.op(0x63, 5)                   # setlocal 5 (cmdLow) -> stack []
    pa.op(0x60, mn_ei)               # getlex ExternalInterface
    pa.op(0x2C, s_sendgame)          # pushstring "MaxisChat.EXSendMessageToGame"
    pa.op(0x2C, s_slash)             # pushstring "/"
    pa.op(0x62, 5)                   # getlocal 5 (cmdLow)
    pa.op(0xA0)                      # add -> "/" + cmdLow
    pa.op(0x4F, mn_call, 2)          # callpropvoid call, 2
    pa.op(0x26)                      # pushtrue
    pa.op(0x48)                      # returnvalue

    pa.label("pause_done")
    new_code = insert_avm2_block(new_code, alias_start, pa.finish())
    verify_avm2_cfg(new_code, "BaseChatWindow.ProcessCommand")

    body["code"] = new_code
    body["max_stack"] = max(body["max_stack"], 8)
    body["local_count"] = max(body["local_count"], r_cur + 1, 12)

    # 3. Patch _OnHelp so /help (and /help level|lvl|vim) lists /level, /lvl, /vim ONLY in Practice matches!
    mi_help = abc.find_method_idx(inst, "_OnHelp")
    hbody = abc.find_body(mi_help)
    assert hbody["exc_count"] == 0
    hcode = bytearray(hbody["code"])
    h_orig_len = len(hcode)

    h_insns = []
    hp = 0
    while hp < len(hcode):
        op, nxt, targets = step_avm2_insn(hcode, hp)
        h_insns.append((hp, op, nxt, targets))
        hp = nxt

    # Hook Point A: locate `getlocal_0; pushnull; pushnull; getlocal 4; callprop[void] AppendMessage(3); [pop]; jump`
    full_start = None
    full_end = None
    for i in range(len(h_insns) - 5):
        if (h_insns[i][1] == 0xD0 and
            h_insns[i + 1][1] == 0x20 and
            h_insns[i + 2][1] == 0x20 and
            h_insns[i + 3][1] == 0x62 and
            hcode[h_insns[i + 3][0] + 1] == 4 and
            h_insns[i + 4][1] in (0x46, 0x4F)):
            mn_idx, _ = read_u30(hcode, h_insns[i + 4][0] + 1)
            if mn_idx == mn_append:
                j = i + 5
                if j < len(h_insns) and h_insns[j][1] == 0x29:  # optional pop
                    j += 1
                assert j < len(h_insns) and h_insns[j][1] == 0x10, "expected jump after full-help AppendMessage"
                full_start = h_insns[i][0]
                full_end = h_insns[j][2]
                break
    assert full_start is not None, "Could not locate full-help AppendMessage block in _OnHelp"

    # Hook Point B: locate `pushnull (0x20); ifeq (0x13)` in the else branch (cmd == null)
    null_ifeq_off = None
    for i in range(len(h_insns) - 1):
        if h_insns[i][0] >= full_end and h_insns[i][1] == 0x20 and h_insns[i + 1][1] == 0x13:
            null_ifeq_off = h_insns[i + 1][0]
            break
    assert null_ifeq_off is not None, "Could not locate cmd == null ifeq in _OnHelp"

    # Hook Point C: locate `getlocal_0; getlocal_1; callproperty GetCommandNameForAlias 1; coerce_s; setlocal_1`
    # so `/help pause`, `/help stop`, `/help s`, `/help unpause`, `/help resume` work in GameChatWindow (even `/help s`!)
    halias_start = None
    halias_end = None
    for i in range(len(h_insns) - 4):
        if (h_insns[i][0] >= full_end and
            h_insns[i][1] == 0xD0 and
            h_insns[i + 1][1] == 0xD1 and
            h_insns[i + 2][1] == 0x46 and
            h_insns[i + 3][1] == 0x85 and
            h_insns[i + 4][1] == 0xD5):
            mn_idx, _ = read_u30(hcode, h_insns[i + 2][0] + 1)
            if mn_idx == mn_get_alias:
                halias_start = h_insns[i][0]
                halias_end = h_insns[i + 4][2]
                break
    assert halias_start is not None, "Could not locate GetCommandNameForAlias block in _OnHelp"
    orig_halias_block = bytes(hcode[halias_start:halias_end])
    assert len(orig_halias_block) >= 4

    s_help_practice   = abc.ensure_string(
        HELP_LEVEL_HTML
        + HELP_BOTLEVEL_HTML
        + HELP_VIM_HTML
        + HELP_CDOFF_HTML
        + HELP_CDON_HTML
        + HELP_RESPAWN_HTML
    )
    s_help_level      = abc.ensure_string(HELP_LEVEL_HTML + HELP_BOTLEVEL_HTML)
    s_help_botlevel   = abc.ensure_string(HELP_BOTLEVEL_HTML)
    s_help_vim        = abc.ensure_string(HELP_VIM_HTML)
    s_help_cdoff      = abc.ensure_string(HELP_CDOFF_HTML)
    s_help_cdon       = abc.ensure_string(HELP_CDON_HTML)
    s_help_respawn    = abc.ensure_string(HELP_RESPAWN_HTML)
    s_help_pause_both = abc.ensure_string(HELP_PAUSE_HTML + HELP_UNPAUSE_HTML)
    s_help_pause      = abc.ensure_string(HELP_PAUSE_HTML)
    s_help_unpause    = abc.ensure_string(HELP_UNPAUSE_HTML)

    h_low = hbody["local_count"]

    ha = Avm2Asm()
    # .full_help: in GameChatWindow ALWAYS append /pause & /unpause; also append practice commands ONLY when m_dgPractice
    ha.label("full_help")
    ha.op(0xD0)                         # getlocal_0
    ha.op(0x60, mn_gamechat)            # getlex GameChatWindow
    ha.op(0xB3)                         # istypelate
    ha.branch(0x12, "do_append_full")   # iffalse do_append_full
    ha.op(0x62, 4)                      # getlocal 4 (helpStr)
    ha.op(0x2C, s_help_pause_both)      # pushstring HELP_PAUSE_HTML + HELP_UNPAUSE_HTML
    ha.op(0xA0)                         # add
    ha.op(0x85)                         # coerce_s
    ha.op(0x63, 4)                      # setlocal 4
    ha.op(0xD0)                         # getlocal_0
    ha.op(0x66, mn_practice)            # getproperty m_dgPractice
    ha.branch(0x12, "do_append_full")   # iffalse do_append_full
    ha.op(0x62, 4)                      # getlocal 4 (helpStr)
    ha.op(0x2C, s_help_practice)        # pushstring all Practice-only help lines
    ha.op(0xA0)                         # add
    ha.op(0x85)                         # coerce_s
    ha.op(0x63, 4)                      # setlocal 4
    ha.label("do_append_full")
    ha.op(0xD0)                         # getlocal_0
    ha.op(0x20)                         # pushnull
    ha.op(0x20)                         # pushnull
    ha.op(0x62, 4)                      # getlocal 4
    ha.op(0x4F, mn_append, 3)           # callpropvoid AppendMessage, 3
    ha.op(0x47)                         # returnvoid

    # .single_help: handle `/help <practice_cmd>` ONLY in Practice mode (strictly forward-only)
    ha.label("single_help")
    ha.op(0xD0)                         # getlocal_0
    ha.op(0x60, mn_gamechat)            # getlex GameChatWindow
    ha.op(0xB3)                         # istypelate
    ha.branch(0x12, "ret_void")         # iffalse ret_void
    ha.op(0xD0)                         # getlocal_0
    ha.op(0x66, mn_practice)            # getproperty m_dgPractice
    ha.branch(0x12, "ret_void")         # iffalse ret_void
    ha.op(0xD1)                         # getlocal_1 (param1)
    ha.op(0x85)                         # coerce_s
    ha.op(0x46, mn_tolower, 0)          # callproperty toLowerCase(), 0
    ha.op(0x85)                         # coerce_s
    ha.op(0x63, h_low)                  # setlocal h_low
    ha.op(0x62, h_low); ha.op(0x2C, s_level);    ha.branch(0x13, "help_level")
    ha.op(0x62, h_low); ha.op(0x2C, s_lvl);      ha.branch(0x13, "help_level")
    ha.op(0x62, h_low); ha.op(0x2C, s_bots);     ha.branch(0x13, "help_botlevel")
    ha.op(0x62, h_low); ha.op(0x2C, s_bot);      ha.branch(0x13, "help_botlevel")
    ha.op(0x62, h_low); ha.op(0x2C, s_botlevel); ha.branch(0x13, "help_botlevel")
    ha.op(0x62, h_low); ha.op(0x2C, s_botlvl);   ha.branch(0x13, "help_botlevel")
    ha.op(0x62, h_low); ha.op(0x2C, s_vim);      ha.branch(0x13, "help_vim")
    ha.op(0x62, h_low); ha.op(0x2C, s_cdoff1);   ha.branch(0x13, "help_cdoff")
    ha.op(0x62, h_low); ha.op(0x2C, s_cdoff2);   ha.branch(0x13, "help_cdoff")
    ha.op(0x62, h_low); ha.op(0x2C, s_cdoff3);   ha.branch(0x13, "help_cdoff")
    ha.op(0x62, h_low); ha.op(0x2C, s_cdoff4);   ha.branch(0x13, "help_cdoff")
    ha.op(0x62, h_low); ha.op(0x2C, s_cdon1);    ha.branch(0x13, "help_cdon")
    ha.op(0x62, h_low); ha.op(0x2C, s_cdon2);    ha.branch(0x13, "help_cdon")
    ha.op(0x62, h_low); ha.op(0x2C, s_cdon3);    ha.branch(0x13, "help_cdon")
    ha.op(0x62, h_low); ha.op(0x2C, s_cdon4);    ha.branch(0x13, "help_cdon")
    ha.op(0x62, h_low); ha.op(0x2C, s_respawn);  ha.branch(0x13, "help_respawn")
    ha.op(0x62, h_low); ha.op(0x2C, s_revive);   ha.branch(0x13, "help_respawn")
    ha.branch(0x10, "ret_void")

    ha.label("help_level")
    ha.op(0xD0); ha.op(0x20); ha.op(0x20); ha.op(0x2C, s_help_level);    ha.op(0x4F, mn_append, 3); ha.op(0x47)
    ha.label("help_botlevel")
    ha.op(0xD0); ha.op(0x20); ha.op(0x20); ha.op(0x2C, s_help_botlevel); ha.op(0x4F, mn_append, 3); ha.op(0x47)
    ha.label("help_vim")
    ha.op(0xD0); ha.op(0x20); ha.op(0x20); ha.op(0x2C, s_help_vim);      ha.op(0x4F, mn_append, 3); ha.op(0x47)
    ha.label("help_cdoff")
    ha.op(0xD0); ha.op(0x20); ha.op(0x20); ha.op(0x2C, s_help_cdoff);    ha.op(0x4F, mn_append, 3); ha.op(0x47)
    ha.label("help_cdon")
    ha.op(0xD0); ha.op(0x20); ha.op(0x20); ha.op(0x2C, s_help_cdon);     ha.op(0x4F, mn_append, 3); ha.op(0x47)
    ha.label("help_respawn")
    ha.op(0xD0); ha.op(0x20); ha.op(0x20); ha.op(0x2C, s_help_respawn);  ha.op(0x4F, mn_append, 3)
    ha.label("ret_void")
    ha.op(0x47)                         # returnvoid

    h_appended = bytearray(ha.finish())

    # Patch Hook Point A in-place (forward jump to full_help)
    full_len = full_end - full_start
    assert full_len >= 4
    h_jmp_delta = h_orig_len - (full_start + 4)
    hcode[full_start:full_end] = b"\x10" + write_s24(h_jmp_delta) + (b"\x02" * (full_len - 4))

    # Patch Hook Point B in-place (forward jump from cmd == null `ifeq` to .single_help)
    single_target = h_orig_len + ha.labels["single_help"]
    ifeq_delta = single_target - (null_ifeq_off + 4)
    hcode[null_ifeq_off + 1 : null_ifeq_off + 4] = write_s24(ifeq_delta)

    h_new_code = bytes(hcode) + bytes(h_appended)

    # Hook Point C: inline pre-alias check for `/help pause|stop|s|unpause|resume` right BEFORE GetCommandNameForAlias
    # (strictly forward-only control flow, ZERO backward jumps!).
    hpa = Avm2Asm()
    hpa.op(0xD0)
    hpa.op(0x60, mn_gamechat)
    hpa.op(0xB3)
    hpa.branch(0x12, "halias_done")
    hpa.op(0xD1)                         # getlocal_1 (param1)
    hpa.op(0x85)                         # coerce_s
    hpa.op(0x46, mn_tolower, 0)          # toLowerCase() -> [low]
    hpa.op(0x2A); hpa.op(0x2C, s_pause);   hpa.branch(0x13, "help_pause_pop")
    hpa.op(0x2A); hpa.op(0x2C, s_stop);    hpa.branch(0x13, "help_pause_pop")
    hpa.op(0x2A); hpa.op(0x2C, s_s);       hpa.branch(0x13, "help_pause_pop")
    hpa.op(0x2A); hpa.op(0x2C, s_unpause); hpa.branch(0x13, "help_unpause_pop")
    hpa.op(0x2C, s_resume);                hpa.branch(0x13, "help_unpause_show")
    hpa.branch(0x10, "halias_done")
    hpa.label("help_pause_pop")
    hpa.op(0x29)
    hpa.op(0xD0); hpa.op(0x20); hpa.op(0x20); hpa.op(0x2C, s_help_pause); hpa.op(0x4F, mn_append, 3); hpa.op(0x47)
    hpa.label("help_unpause_pop")
    hpa.op(0x29)
    hpa.label("help_unpause_show")
    hpa.op(0xD0); hpa.op(0x20); hpa.op(0x20); hpa.op(0x2C, s_help_unpause); hpa.op(0x4F, mn_append, 3); hpa.op(0x47)
    hpa.label("halias_done")

    h_new_code = insert_avm2_block(h_new_code, halias_start, hpa.finish())
    verify_avm2_cfg(h_new_code, "BaseChatWindow._OnHelp")

    hbody["code"] = h_new_code
    hbody["max_stack"] = max(hbody["max_stack"], 5)
    hbody["local_count"] = max(hbody["local_count"], h_low + 1)

    # 4. Patch BaseChatWindow.RegisterCommands: add League /mute and /unmute commands natively
    mi_rc = abc.find_method_idx(inst, "RegisterCommands")
    b_rc = abc.find_body(mi_rc)
    assert b_rc["exc_count"] == 0 and b_rc["code"][-1] == 0x47
    mn_regcmd_bcw = None
    mn_onblock = None
    mn_onunblock = None
    for tr in inst["traits"]:
        kind, payload = abc.multinames[tr["name_mn"] - 1]
        if kind in (0x07, 0x0D):
            nm = abc.str_at(payload[1])
            if nm == "RegisterCommand":
                mn_regcmd_bcw = tr["name_mn"]
            elif nm == "_OnBlock":
                mn_onblock = tr["name_mn"]
            elif nm == "_OnUnBlock":
                mn_onunblock = tr["name_mn"]
    assert mn_regcmd_bcw and mn_onblock and mn_onunblock, "RegisterCommand/_OnBlock/_OnUnBlock missing on BaseChatWindow"
    rca = Avm2Asm()
    # this.RegisterCommand("mute", 1, "block", this._OnBlock)
    rca.op(0xD0)
    rca.op(0x2C, abc.ensure_string("mute"))
    rca.pushbyte(1)
    rca.op(0x2C, abc.ensure_string("block"))
    rca.op(0xD0); rca.op(0x66, mn_onblock)
    rca.op(0x4F, mn_regcmd_bcw, 4)
    # this.RegisterCommand("unmute", 1, "unblock", this._OnUnBlock)
    rca.op(0xD0)
    rca.op(0x2C, abc.ensure_string("unmute"))
    rca.pushbyte(1)
    rca.op(0x2C, abc.ensure_string("unblock"))
    rca.op(0xD0); rca.op(0x66, mn_onunblock)
    rca.op(0x4F, mn_regcmd_bcw, 4)
    b_rc["code"] = insert_avm2_block(b_rc["code"], len(b_rc["code"]) - 1, rca.finish())
    verify_avm2_cfg(b_rc["code"], "BaseChatWindow.RegisterCommands")
    b_rc["max_stack"] = max(b_rc["max_stack"], 6)

    # 5. BaseChatWindow::AppendMessage(channel, persona, message):
    #    Keep [team] and player name in team/enemy colors, but render the message body white
    #    (#FFFFFF) like [all] in both lobby and in-game chat windows.
    mi_am = abc.find_method_idx(inst, "AppendMessage")
    b_am = abc.find_body(mi_am)
    assert b_am["exc_count"] == 0
    am_code = bytes(b_am["code"])
    am_insns = []
    p_am = 0
    while p_am < len(am_code):
        op, nxt, tgts = step_avm2_insn(am_code, p_am)
        if op not in (0xEF, 0xF0, 0xF1):  # ignore debug/debugline/debugfile opcodes
            am_insns.append((p_am, op, nxt, tgts))
        p_am = nxt
    am_insert_pt = None
    for i in range(len(am_insns) - 7):
        if (am_insns[i][1] == 0xD3 and
            am_insns[i + 1][1] == 0x20 and
            am_insns[i + 2][1] == 0x13 and
            am_insns[i + 3][1] == 0x62 and
            am_insns[i + 4][1] == 0xD3 and
            am_insns[i + 5][1] == 0xA0 and
            am_insns[i + 6][1] == 0x85 and
            am_insns[i + 7][1] == 0x63):
            am_insert_pt = am_insns[i + 3][0]
            break
    assert am_insert_pt is not None, "Could not locate message append block in BaseChatWindow.AppendMessage"
    mn_mname = abc.find_qname_any_ns_kind("", "m_name")
    if mn_mname is None:
        mn_mname = abc.ensure_qname(0x16, "", "m_name")
    am = Avm2Asm()
    am.op(0xD1)                                             # getlocal_1 (channel)
    am.op(0x20)                                             # pushnull
    am.branch(0x13, "skip_team_white")                      # ifeq skip_team_white
    am.op(0xD1); am.op(0x66, mn_mname)                      # channel.m_name
    am.op(0x2C, abc.ensure_string("team"))                  # "team"
    am.branch(0x14, "skip_team_white")                      # ifne skip_team_white
    am.op(0x2C, abc.ensure_string('<font color="#FFFFFF">'))
    am.op(0xD3)                                             # getlocal_3 (message)
    am.op(0xA0)                                             # add
    am.op(0x2C, abc.ensure_string("</font>"))
    am.op(0xA0)                                             # add
    am.op(0x85)                                             # coerce_s
    am.op(0xD7)                                             # setlocal_3
    am.label("skip_team_white")
    b_am["code"] = insert_avm2_block(am_code, am_insert_pt, am.finish())
    verify_avm2_cfg(b_am["code"], "BaseChatWindow.AppendMessage")

    # Prepend white unbracketed match timestamp ("11:09 ") to EVERY GameChatWindow line right before
    # TextFieldEx.appendHtml(m_chatText, htmlStr) — covers normal pings (Missing/Danger/etc.), team/all chat,
    # whispers, and system messages uniformly!
    am_code2 = b_am["code"]
    ah_pos = None
    p = 0
    while p < len(am_code2):
        op, nxt, _ = step_avm2_insn(am_code2, p)
        if op in (0x46, 0x4F):  # callproperty / callpropvoid
            mn_i, p2 = read_u30(am_code2, p + 1)
            argc, _ = read_u30(am_code2, p2)
            k, d = abc.multinames[mn_i - 1]
            if k in (0x07, 0x0D) and abc.str_at(d[1]) == "appendHtml" and argc == 2:
                ah_pos = p
                break
        p = nxt
    assert ah_pos is not None, "TextFieldEx.appendHtml(2) call not found in BaseChatWindow.AppendMessage"
    mn_pingfmt_am = abc.ensure_qname(0x16, "", "PingChatFmt")
    mn_pretime    = abc.ensure_qname(0x16, "", "prependTime")
    tmp_reg = b_am["local_count"]
    b_am["local_count"] = tmp_reg + 1
    pt = Avm2Asm()
    pt.op(0x63, tmp_reg)                      # setlocal tmp_reg
    pt.op(0x60, mn_pingfmt_am)                # getlex PingChatFmt
    pt.op(0xD0)                               # getlocal_0 (this)
    pt.op(0x62, tmp_reg)                      # getlocal tmp_reg (htmlStr)
    pt.op(0x46, mn_pretime, 2)                # callproperty prependTime 2 -> [newHtmlStr]
    b_am["code"] = insert_avm2_block(am_code2, ah_pos, pt.finish())
    verify_avm2_cfg(b_am["code"], "BaseChatWindow.AppendMessage (with timestamp)")
    b_am["max_stack"] = max(b_am["max_stack"], 8)

    # 6. Lobby & frontend chat mouse-wheel scrolling fix:
    #    - Hook BaseChatWindow._OnAddedToStage & BaseChatWindow.Activate -> PingChatFmt.registerChatWin(this)
    #      so a single stage-level MOUSE_WHEEL capture listener scrolls any visible frontend chat window
    #      anywhere over the chat box (not only over the right-side scrollbar). GameChatWindow is skipped inside
    #      PingChatFmt so in-game chat and camera zoom remain untouched.
    #    - Replace BaseChatWindow._OnMouseScroll -> PingChatFmt.onChatWheel(this, e) to fix the stock
    #      `e.delta * 0.25 * SCROLL_SPEED` (= 0.5) sub-integer rounding bug against ScrollBar's Math.round().
    mn_reg_chatwin = abc.ensure_qname(0x16, "", "registerChatWin")
    mn_on_chatwhl  = abc.ensure_qname(0x16, "", "onChatWheel")

    for hook_m in ("_OnAddedToStage", "Activate"):
        mi_h = abc.find_method_idx(inst, hook_m)
        b_h = abc.find_body(mi_h)
        assert b_h["exc_count"] == 0, f"BaseChatWindow.{hook_m}: unexpected exc_count={b_h['exc_count']}"
        ins_h = find_prologue_insert_point(b_h["code"])
        ha = Avm2Asm()
        ha.op(0x60, mn_pingfmt_am)          # getlex PingChatFmt
        ha.op(0xD0)                         # getlocal_0 (this)
        ha.op(0x4F, mn_reg_chatwin, 1)      # callpropvoid registerChatWin, 1
        b_h["code"] = insert_avm2_block(b_h["code"], ins_h, ha.finish())
        verify_avm2_cfg(b_h["code"], f"BaseChatWindow.{hook_m}")
        b_h["max_stack"] = max(b_h["max_stack"], 3)

    mi_whl = abc.find_method_idx(inst, "_OnMouseScroll")
    b_whl = abc.find_body(mi_whl)
    assert b_whl["exc_count"] == 0, f"BaseChatWindow._OnMouseScroll: unexpected exc_count={b_whl['exc_count']}"
    wa = Avm2Asm()
    wa.op(0xD0)                             # getlocal_0 (this)
    wa.op(0x30)                             # pushscope
    wa.op(0x60, mn_pingfmt_am)              # getlex PingChatFmt
    wa.op(0xD0)                             # getlocal_0 (this)
    wa.op(0xD1)                             # getlocal_1 (e:MouseEvent)
    wa.op(0x4F, mn_on_chatwhl, 2)           # callpropvoid onChatWheel, 2
    wa.op(0x47)                             # returnvoid
    b_whl["code"] = wa.finish()
    verify_avm2_cfg(b_whl["code"], "BaseChatWindow._OnMouseScroll")
    b_whl["max_stack"] = max(b_whl["max_stack"], 4)

    return (orig_pc_len, len(new_code)), (h_orig_len, len(hbody["code"]))


def patch_chat_manager_practice_lobby(abc: ABCFile) -> tuple[int, tuple[int, int]]:
    """Route CHAT_CONTEXT_PRACTICE_GAME_LOBBY (7) to m_customGameChat with 'Practice Lobby Chat'.

    Because practicelobby.go renders Practice Group lobbies (type 4, GameFlags 0x412) inside
    CustomMatchLobbyUI / CustomGameLobbyView (which reparents, scales, and positions m_customGameChat),
    mapping CHAT_CONTEXT_PRACTICE_GAME_LOBBY -> m_customGameChat in ChatManager gives Practice Group
    a full working lobby chat titled 'Practice Lobby Chat' while keeping Custom Game lobbies titled
    'Custom Game Lobby Chat' and preserving clean Deactivate/DeParent transitions.
    """
    inst = abc.find_instance("maxis.chat.manager", "ChatManager")
    assert inst is not None, "ChatManager not found"

    mn_custom = None
    mn_practice = None
    mn_ctx = None
    for tr in inst["traits"]:
        mi_tr = abc.mn_info(tr["name_mn"])
        if mi_tr and len(mi_tr) >= 4:
            if mi_tr[3] == "m_customGameChat":
                mn_custom = tr["name_mn"]
            elif mi_tr[3] == "m_practiceGameChat":
                mn_practice = tr["name_mn"]
            elif mi_tr[3] == "m_chatContext":
                mn_ctx = tr["name_mn"]
    assert mn_custom and mn_practice and mn_ctx, "ChatManager private chat traits missing"

    mn_act_msg = abc.find_qname_any_ns_kind("", "activationChatMessage")
    if mn_act_msg is None:
        mn_act_msg = abc.ensure_qname(0x16, "", "activationChatMessage")
    mn_activate = abc.find_qname_any_ns_kind("", "Activate")
    if mn_activate is None:
        mn_activate = abc.ensure_qname(0x16, "", "Activate")
    mn_deactivate = abc.find_qname_any_ns_kind("", "Deactivate")
    if mn_deactivate is None:
        mn_deactivate = abc.ensure_qname(0x16, "", "Deactivate")
    s_practice_title = abc.ensure_string("Practice Lobby Chat")

    # 1. ChatManager._GetWindowForChatContext: replace `getproperty m_practiceGameChat` -> `getproperty m_customGameChat`
    mi_get = abc.find_method_idx(inst, "_GetWindowForChatContext")
    b_get = abc.find_body(mi_get)
    assert b_get["exc_count"] == 0
    gcode = bytearray(b_get["code"])
    u30_prac = write_u30(mn_practice)
    u30_cust = write_u30(mn_custom)
    assert len(u30_prac) == len(u30_cust), (
        f"ChatManager u30 length mismatch: prac={len(u30_prac)} cust={len(u30_cust)}"
    )
    swaps = 0
    p = 0
    while p < len(gcode):
        op, nxt, _ = step_avm2_insn(gcode, p)
        if op == 0x66:
            v, _ = read_u30(gcode, p + 1)
            if v == mn_practice:
                gcode[p + 1 : nxt] = u30_cust
                swaps += 1
        p = nxt
    assert swaps == 1, f"ChatManager._GetWindowForChatContext: expected 1 m_practiceGameChat swap, got {swaps}"
    b_get["code"] = bytes(gcode)
    verify_avm2_cfg(b_get["code"], "ChatManager._GetWindowForChatContext")

    # 2. ChatManager.SetChatContext(ctx): set activationChatMessage before Activate() runs
    mi_set = abc.find_method_idx(inst, "SetChatContext")
    b_set = abc.find_body(mi_set)
    assert b_set["exc_count"] == 0
    orig_set_len = len(b_set["code"])
    ins_pt = find_prologue_insert_point(b_set["code"])
    a = Avm2Asm()
    a.op(0xD0); a.op(0x66, mn_custom)               # this.m_customGameChat
    a.op(0x20)                                      # pushnull
    a.branch(0x13, "sc_done")                       # ifeq sc_done
    a.op(0xD0); a.op(0x66, mn_ctx)                  # this.m_chatContext
    a.op(0xD1)                                      # local_1 (newCtx)
    a.branch(0x13, "sc_done")                       # ifeq sc_done
    # if (newCtx == 7) { m_customGameChat.activationChatMessage = "Practice Lobby Chat"; if (oldCtx == 1) reactivate; }
    a.op(0xD1); a.pushbyte(7)
    a.branch(0x14, "sc_check_custom")               # ifne sc_check_custom
    a.op(0xD0); a.op(0x66, mn_custom)
    a.op(0x2C, s_practice_title)
    a.op(0x61, mn_act_msg)                          # .activationChatMessage = "Practice Lobby Chat"
    a.op(0xD0); a.op(0x66, mn_ctx); a.pushbyte(1)
    a.branch(0x14, "sc_done")                       # ifne sc_done
    a.op(0xD0); a.op(0x66, mn_custom); a.op(0x4F, mn_deactivate, 0)
    a.op(0xD0); a.op(0x66, mn_custom); a.op(0x4F, mn_activate, 0)
    a.branch(0x10, "sc_done")
    # else if (newCtx == 1) { m_customGameChat.activationChatMessage = null; if (oldCtx == 7) reactivate; }
    a.label("sc_check_custom")
    a.op(0xD1); a.pushbyte(1)
    a.branch(0x14, "sc_done")                       # ifne sc_done
    a.op(0xD0); a.op(0x66, mn_custom)
    a.op(0x20)
    a.op(0x61, mn_act_msg)                          # .activationChatMessage = null
    a.op(0xD0); a.op(0x66, mn_ctx); a.pushbyte(7)
    a.branch(0x14, "sc_done")                       # ifne sc_done
    a.op(0xD0); a.op(0x66, mn_custom); a.op(0x4F, mn_deactivate, 0)
    a.op(0xD0); a.op(0x66, mn_custom); a.op(0x4F, mn_activate, 0)
    a.label("sc_done")
    b_set["code"] = insert_avm2_block(b_set["code"], ins_pt, a.finish())
    verify_avm2_cfg(b_set["code"], "ChatManager.SetChatContext")
    b_set["max_stack"] = max(b_set["max_stack"], 4)

    return swaps, (orig_set_len, len(b_set["code"]))


def patch_game_chat_window(abc: ABCFile):
    inst = abc.find_instance("maxis.chat.windows", "GameChatWindow")
    assert inst is not None, "GameChatWindow not found"

    mn_practice = abc.ensure_qname(0x16, "", "m_dgPractice")
    mn_probed   = abc.ensure_qname(0x16, "", "m_dgFocusProbed")
    mn_ei       = abc.find_qname_any_ns_kind("flash.external", "ExternalInterface")
    assert mn_ei is not None, "ExternalInterface missing in GameChatWindow ABC"
    mn_call     = abc.find_qname_any_ns_kind("", "call")
    if mn_call is None:
        mn_call = abc.ensure_qname(0x16, "", "call")

    s_sendemote = abc.ensure_string("MaxisChat.SendEmote")
    s_spec_msg  = abc.ensure_string(SPECTATOR_SURRENDER_STR)
    s_is_spec   = abc.ensure_string("Global.IsPlayerSpectating")

    results = {}

    # 1. GameChatWindow::Activate()
    mi_act = abc.find_method_idx(inst, "Activate")
    b_act = abc.find_body(mi_act)
    assert b_act["exc_count"] == 0
    ins_pt = find_prologue_insert_point(b_act["code"])
    a = Avm2Asm()
    a.op(0xD0); a.op(0x27); a.op(0x61, mn_practice)   # this.m_dgPractice = false
    a.op(0xD0); a.op(0x27); a.op(0x61, mn_probed)     # this.m_dgFocusProbed = false
    a.op(0x60, mn_ei)                                  # getlex ExternalInterface
    a.op(0x2C, s_sendemote)                            # pushstring "MaxisChat.SendEmote"
    a.pushshort(1000)                                  # pushshort 1000
    a.op(0x4F, mn_call, 2)                             # callpropvoid call, 2
    prefix = a.finish()
    old_len = len(b_act["code"])
    b_act["code"] = b_act["code"][:ins_pt] + prefix + b_act["code"][ins_pt:]
    b_act["max_stack"] = max(b_act["max_stack"], 5)
    results["Activate"] = (old_len, len(b_act["code"]))

    # 2. GameChatWindow::OnAcquireFocus()
    #    Probe practice mode once on first focus.
    mi_foc = abc.find_method_idx(inst, "OnAcquireFocus")
    b_foc = abc.find_body(mi_foc)
    assert b_foc["exc_count"] == 0
    ins_pt = find_prologue_insert_point(b_foc["code"])
    a = Avm2Asm()
    a.op(0xD0); a.op(0x66, mn_practice)                # this.m_dgPractice
    a.branch(0x11, "skip_probe")                       # iftrue skip_probe
    a.op(0xD0); a.op(0x66, mn_probed)                  # this.m_dgFocusProbed
    a.branch(0x11, "skip_probe")                       # iftrue skip_probe
    a.op(0xD0); a.op(0x26); a.op(0x61, mn_probed)      # this.m_dgFocusProbed = true
    a.op(0x60, mn_ei)
    a.op(0x2C, s_sendemote)
    a.pushshort(1000)
    a.op(0x4F, mn_call, 2)
    a.label("skip_probe")
    prefix = a.finish()
    old_len = len(b_foc["code"])
    b_foc["code"] = insert_avm2_block(b_foc["code"], ins_pt, prefix)
    verify_avm2_cfg(b_foc["code"], "GameChatWindow.OnAcquireFocus")
    b_foc["max_stack"] = max(b_foc["max_stack"], 5)
    results["OnAcquireFocus"] = (old_len, len(b_foc["code"]))

    # 3. GameChatWindow::OnGameSystemMessage(contents, type)
    mi_sys = abc.find_method_idx(inst, "OnGameSystemMessage")
    b_sys = abc.find_body(mi_sys)
    assert b_sys["exc_count"] == 0
    mn_pingfmt_sys = abc.ensure_qname(0x16, "", "PingChatFmt")
    mn_onsysmsg    = abc.ensure_qname(0x16, "", "onSysMsg")
    ins_pt = find_prologue_insert_point(b_sys["code"])
    a = Avm2Asm()
    a.op(0xD1)                                         # getlocal_1 (contents)
    a.op(0x2C, s_spec_msg)                             # pushstring "Surrender is not available to spectators"
    a.branch(0x14, "orig_sys")                         # ifne orig_sys
    a.op(0x60, mn_ei)                                  # getlex ExternalInterface
    a.op(0x2C, s_is_spec)                              # pushstring "Global.IsPlayerSpectating"
    a.op(0x46, mn_call, 1)                             # callproperty call, 1
    a.branch(0x11, "orig_sys")                         # iftrue orig_sys (real spectator sees real message!)
    a.op(0xD0); a.op(0x26); a.op(0x61, mn_practice)    # this.m_dgPractice = true
    a.op(0x47)                                         # returnvoid (100% silent!)
    a.label("orig_sys")
    a.op(0x60, mn_pingfmt_sys)                         # getlex PingChatFmt
    a.op(0xD0)                                         # getlocal_0 (this)
    a.op(0xD1)                                         # getlocal_1 (contents)
    a.op(0x4F, mn_onsysmsg, 2)                         # callpropvoid onSysMsg(this, contents)
    prefix = a.finish()
    old_len = len(b_sys["code"])
    b_sys["code"] = insert_avm2_block(b_sys["code"], ins_pt, prefix)
    verify_avm2_cfg(b_sys["code"], "GameChatWindow.OnGameSystemMessage")
    b_sys["max_stack"] = max(b_sys["max_stack"], 5)
    results["OnGameSystemMessage"] = (old_len, len(b_sys["code"]))

    # 4. GameChatWindow::OnTeamMessage(channelId, persona, message)
    #    Intercepts Dawngate Reborn info pings (~DP|...) and silent ally cooldown syncs (~DS|..., ~DQ)
    #    via PingChatFmt.handle(this, persona, message):
    #      0 -> normal team chat message (falls through to original OnTeamMessage)
    #      1 -> silent sync (~DS / ~DQ; returns immediately with zero chat output & zero fade reset)
    #      2 -> formatted info ping (~DP; calls private _ResetFade() when unfocused, then returns)
    mi_tm = abc.find_method_idx(inst, "OnTeamMessage")
    b_tm = abc.find_body(mi_tm)
    assert b_tm["exc_count"] == 0

    mn_pingfmt = abc.ensure_qname(0x16, "", "PingChatFmt")
    mn_handle  = abc.ensure_qname(0x16, "", "handle")
    mn_tinput  = abc.find_qname_any_ns_kind("", "m_textInput")
    if mn_tinput is None:
        mn_tinput = abc.ensure_qname(0x16, "", "m_textInput")
    mn_focused = abc.find_qname_any_ns_kind("", "focused")
    if mn_focused is None:
        mn_focused = abc.ensure_qname(0x16, "", "focused")

    # Resolve _ResetFade's exact private/protected multiname from GameChatWindow's own traits!
    mn_resetfade = None
    for tr in inst["traits"]:
        kind, payload = abc.multinames[tr["name_mn"] - 1]
        if kind in (0x07, 0x0D) and abc.str_at(payload[1]) == "_ResetFade":
            mn_resetfade = tr["name_mn"]
            break
    assert mn_resetfade is not None, "_ResetFade trait not found on GameChatWindow"

    ins_pt = find_prologue_insert_point(b_tm["code"])
    a = Avm2Asm()
    a.op(0x60, mn_pingfmt)                             # getlex PingChatFmt
    a.op(0xD0)                                         # getlocal_0 (this)
    a.op(0xD2)                                         # getlocal_2 (persona)
    a.op(0xD3)                                         # getlocal_3 (message)
    a.op(0x46, mn_handle, 3)                           # callproperty handle(3) -> [rc]
    a.op(0x2A)                                         # dup -> [rc, rc]
    a.pushbyte(0)                                      # pushbyte 0
    a.branch(0x13, "orig_tm_pop")                      # ifeq orig_tm_pop -> [rc]
    a.pushbyte(1)                                      # pushbyte 1
    a.branch(0x13, "silent_tm_ret")                    # ifeq silent_tm_ret -> []
    # rc == 2: reset chat fade if text input is not focused, then return
    a.op(0xD0); a.op(0x66, mn_tinput); a.op(0x66, mn_focused)
    a.pushbyte(0)
    a.branch(0x14, "silent_tm_ret")                    # ifne silent_tm_ret (focused != 0)
    a.op(0xD0); a.op(0x4F, mn_resetfade, 0)            # this._ResetFade()
    a.label("silent_tm_ret")
    a.op(0x47)                                         # returnvoid
    a.label("orig_tm_pop")
    a.op(0x29)                                         # pop rc -> []
    tm_prefix = a.finish()
    old_tm_len = len(b_tm["code"])
    b_tm["code"] = insert_avm2_block(b_tm["code"], ins_pt, tm_prefix)
    verify_avm2_cfg(b_tm["code"], "GameChatWindow.OnTeamMessage")
    b_tm["max_stack"] = max(b_tm["max_stack"], 6)
    results["OnTeamMessage"] = (old_tm_len, len(b_tm["code"]))

    # 5. GameChatWindow constructor (iinit):
    #    - Register /allchat via public AliasChannel("allchat", ChatChannels.GAME, local_1).
    #      (/all, /a, /game, /g, /l are already registered by RegisterChannel/AliasChannel.)
    #    - Register /d (dance) and /j (joke) via protected RegisterCommand (resolved from iinit itself).
    #    - Set this.m_gameChat.m_name = "all" AFTER channel & alias registration so both
    #      "Switched to all" and "[all] [Player] (Shaper): ..." display "all" instead of "game",
    #      while keeping internal dictionary key "game" intact for Shift+Enter and all aliases.
    b_ctor = abc.find_body(inst["iinit"])
    assert b_ctor["exc_count"] == 0
    ctor_code = bytes(b_ctor["code"])
    orig_ctor_len = len(ctor_code)

    mn_ch_cls = abc.find_qname_any_ns_kind("maxis.chat", "ChatChannels")
    if mn_ch_cls is None:
        mn_ch_cls = abc.find_qname_any_ns_kind("maxis.chat.channels", "ChatChannels")
    if mn_ch_cls is None:
        mn_ch_cls = abc.find_qname_any_ns_kind("", "ChatChannels")
    assert mn_ch_cls is not None, "ChatChannels multiname not found"
    mn_ch_game = abc.find_qname_any_ns_kind("", "GAME")
    assert mn_ch_game is not None, "ChatChannels.GAME multiname not found"

    # Resolve exact private trait multinames on GameChatWindow (m_gameChat, m_teamChat, _OnEmoteDance, _OnEmoteJoke)
    mn_game_chat = None
    mn_team_chat = None
    mn_emote_dance = None
    mn_emote_joke = None
    for tr in inst["traits"]:
        kind, payload = abc.multinames[tr["name_mn"] - 1]
        if kind in (0x07, 0x0D):
            nm = abc.str_at(payload[1])
            if nm == "m_gameChat":
                mn_game_chat = tr["name_mn"]
            elif nm == "m_teamChat":
                mn_team_chat = tr["name_mn"]
            elif nm == "_OnEmoteDance":
                mn_emote_dance = tr["name_mn"]
            elif nm == "_OnEmoteJoke":
                mn_emote_joke = tr["name_mn"]
    assert mn_game_chat and mn_team_chat and mn_emote_dance and mn_emote_joke, "GameChatWindow traits missing"

    # Resolve exact protected RegisterCommand & public AliasChannel multinames already used in GameChatWindow.iinit
    mn_regcmd_gcw = None
    mn_alias_ch = None
    pos = 0
    while pos < len(ctor_code):
        op, nxt, _ = step_avm2_insn(ctor_code, pos)
        if op in (0x46, 0x4F):
            val, _ = read_u30(ctor_code, pos + 1)
            mi_c = abc.mn_info(val)
            if mi_c and len(mi_c) > 3:
                if mi_c[3] == "RegisterCommand":
                    mn_regcmd_gcw = val
                elif mi_c[3] == "AliasChannel":
                    mn_alias_ch = val
        pos = nxt
    assert mn_regcmd_gcw is not None, "protected RegisterCommand multiname not found in GameChatWindow.iinit"
    assert mn_alias_ch is not None, "public AliasChannel multiname not found in GameChatWindow.iinit"
    mn_m_name = abc.find_qname_any_ns_kind("", "m_name") or abc.ensure_qname(0x16, "", "m_name")

    assert ctor_code[-1] == 0x47, f"Expected returnvoid at end of GameChatWindow ctor, got 0x{ctor_code[-1]:02x}"

    ca = Avm2Asm()
    # Channel alias for /allchat (local_1 is helpGame; /all, /a, /g, /game, /l already exist)
    ca.op(0xD0)                                         # this
    ca.op(0x2C, abc.ensure_string("allchat"))           # alias name
    ca.op(0x60, mn_ch_cls); ca.op(0x66, mn_ch_game)     # ChatChannels.GAME
    ca.op(0xD1)                                         # local_1 (helpGame)
    ca.op(0x4F, mn_alias_ch, 3)                         # this.AliasChannel("allchat", ChatChannels.GAME, helpGame)
    # Emote shortcuts: /d (dance) and /j (joke) via protected RegisterCommand
    for cmd_str, cb_mn in (("d", mn_emote_dance), ("j", mn_emote_joke)):
        ca.op(0xD0)
        ca.op(0x2C, abc.ensure_string(cmd_str))
        ca.pushbyte(0)
        ca.op(0x2C, abc.ensure_string("emotes"))
        ca.op(0xD0); ca.op(0x66, cb_mn)
        ca.op(0x4F, mn_regcmd_gcw, 4)
    # Rename m_gameChat's display name from "game" -> "all" (keep m_teamChat = "team" so channel lookup never breaks;
    # PingChatFmt.prependTime capitalizes [all]/[team] -> [All]/[Team] purely at display time)
    ca.op(0xD0); ca.op(0x66, mn_game_chat)              # this.m_gameChat
    ca.op(0x2C, abc.ensure_string("all"))               # "all"
    ca.op(0x61, mn_m_name)                              # .m_name = "all"

    ctor_code = insert_avm2_block(ctor_code, len(ctor_code) - 1, ca.finish())
    verify_avm2_cfg(ctor_code, "GameChatWindow.iinit")
    b_ctor["code"] = ctor_code
    b_ctor["max_stack"] = max(b_ctor["max_stack"], 6)
    results["iinit"] = (orig_ctor_len, len(ctor_code))

    return results


def build_parasite_timer_abc() -> bytes:
    """Build a standalone, mxmlc-identical ABC file defining:
        public class ParasiteTimerTip extends flash.display.MovieClip
    Injected into UI/Scaleform/CDN/swf/code/UIRuntime.gfx at charID=2005, depth=2005
    (matching OpenDawngateServer's RoleVimTip at 2004, ProfileModes at 2003, etc.).

    Behavior:
      - Waits 5 s after startup (matching RoleVimTip so Gravity DI finishes booting), then every
        500 ms locates stage directly via getDefinitionByName(GInjector).getInstance(IStageController).stage
        (never ApplicationDomain.currentDomain.hasDefinition, which Scaleform GFx redirects to
        VM::SystemDomain at 0x00e183c0!), walks stage -> "hud" -> the live minimap container
        (any DisplayObjectContainer with getChildByName("mcMinimap") != null).
      - Attaches a click-through, bold white ($Body 12pt #FFFFFF, alpha 0.85 + 2px black GlowFilter)
        56x20 TextField directly on top of the minimap container, centered over mcMinimap (+102, +120).
      - Every 250 ms queries ExternalInterface.call("Global.GetAbilityDescription",
        "modifier_DG_ParasiteTimer"), parses "dgpara <secs>", displays "M:SS" while secs > 0,
        hides when <= 0 (alive or non-Parasite map), tracks SwapCorners automatically, and
        detaches cleanly when the match ends so subsequent matches re-attach cleanly.
      - Zero diagnostic spam in normal operation; onFrame catches unexpected Errors (max 10).
    """
    AS3_NS = "http://adobe.com/AS3/2006/builtin"

    # Build fresh constant pools
    ints = [-10000]                                     # 1: -10000
    uints = [0xFFFFFF, 0x000000]                        # 1: white, 2: black
    doubles = [struct.pack("<d", 1.0), struct.pack("<d", 0.85)]  # 1: 1.0, 2: 0.85
    strings = []
    namespaces = []
    ns_sets = []
    multinames = []

    def add_str(s: str) -> int:
        b = s.encode("utf-8")
        for i, ex in enumerate(strings):
            if ex == b:
                return i + 1
        strings.append(b)
        return len(strings)

    def add_ns(kind: int, name: str) -> int:
        ni = add_str(name)
        for i, (k, eni) in enumerate(namespaces):
            if k == kind and eni == ni:
                return i + 1
        namespaces.append((kind, ni))
        return len(namespaces)

    def add_nss(ns_list) -> int:
        lst = list(ns_list)
        for i, ex in enumerate(ns_sets):
            if ex == lst:
                return i + 1
        ns_sets.append(lst)
        return len(ns_sets)

    def qn(ns_kind: int, ns_name: str, name: str) -> int:
        nsi = add_ns(ns_kind, ns_name)
        nmi = add_str(name)
        for i, (k, pl) in enumerate(multinames):
            if k == 0x07 and pl == (nsi, nmi):
                return i + 1
        multinames.append((0x07, (nsi, nmi)))
        return len(multinames)

    def pub(ns_name: str, name: str) -> int:
        return qn(0x16, ns_name, name)

    def as3(name: str) -> int:
        return qn(0x08, AS3_NS, name)

    # Protected namespace for ParasiteTimerTip (matches mxmlc flags=0x09)
    ns_pub_empty = add_ns(0x16, "")
    ns_prot_self = add_ns(0x18, "ParasiteTimerTip")
    nss_pub = add_nss([ns_pub_empty])

    # MultinameL for array indexing q[qi], dq[qi]
    multinames.append((0x1B, (nss_pub,)))
    mn_arr = len(multinames)

    # Core class / type QNames
    mn_self     = pub("", "ParasiteTimerTip")
    mn_obj      = pub("", "Object")
    mn_evd      = pub("flash.events", "EventDispatcher")
    mn_disp     = pub("flash.display", "DisplayObject")
    mn_io       = pub("flash.display", "InteractiveObject")
    mn_doc      = pub("flash.display", "DisplayObjectContainer")
    mn_spr      = pub("flash.display", "Sprite")
    mn_mc       = pub("flash.display", "MovieClip")
    mn_stg      = pub("flash.display", "Stage")
    mn_evt      = pub("flash.events", "Event")
    mn_err      = pub("", "Error")
    mn_bool     = pub("", "Boolean")
    mn_int      = pub("", "int")
    mn_str      = pub("", "String")
    mn_void     = pub("", "void")
    mn_cls_t    = pub("", "Class")
    mn_arr_t    = pub("", "Array")
    mn_ioex     = pub("scaleform.gfx", "InteractiveObjectEx")
    mn_tf       = pub("flash.text", "TextField")
    mn_fmt      = pub("flash.text", "TextFormat")
    mn_glow     = pub("flash.filters", "GlowFilter")
    mn_ei       = pub("flash.external", "ExternalInterface")
    mn_getdef   = pub("flash.utils", "getDefinitionByName")
    mn_gettimer = pub("flash.utils", "getTimer")
    mn_parseint = pub("", "parseInt")

    # AS3 built-in namespace (0x08) QNames
    mn_push     = as3("push")
    mn_indexof  = as3("indexOf")
    mn_substr   = as3("substring")
    mn_charat   = as3("charAt")

    # Public instance slot QNames on ParasiteTimerTip
    mn_s_off      = pub("", "off")
    mn_s_errcnt   = pub("", "errCnt")
    mn_s_t0       = pub("", "t0")
    mn_s_stage    = pub("", "stageRef")
    mn_s_lastwalk = pub("", "lastWalk")
    mn_s_lastask  = pub("", "lastAsk")
    mn_s_mini     = pub("", "mini")
    mn_s_mcmap    = pub("", "mcMap")
    mn_s_tf       = pub("", "tf")
    mn_s_lasttxt  = pub("", "lastText")

    # Public instance method QNames on ParasiteTimerTip
    mn_m_onframe  = pub("", "onFrame")
    mn_m_findmini = pub("", "findMini")
    mn_m_attach   = pub("", "attach")
    mn_m_frame    = pub("", "frame")

    # Flash / Scaleform property & method QNames
    mn_mouse      = pub("", "mouseEnabled")
    mn_mousech    = pub("", "mouseChildren")
    mn_addel      = pub("", "addEventListener")
    mn_remel      = pub("", "removeEventListener")
    mn_enterframe = pub("", "ENTER_FRAME")
    mn_call       = pub("", "call")
    mn_err_var    = pub("", "err")
    mn_getinst    = pub("", "getInstance")
    mn_stage      = pub("", "stage")
    mn_numch      = pub("", "numChildren")
    mn_getch      = pub("", "getChildAt")
    mn_getchname  = pub("", "getChildByName")
    mn_name       = pub("", "name")
    mn_length     = pub("", "length")
    mn_embed      = pub("", "embedFonts")
    mn_select     = pub("", "selectable")
    mn_width      = pub("", "width")
    mn_height     = pub("", "height")
    mn_alpha      = pub("", "alpha")
    mn_visible    = pub("", "visible")
    mn_align      = pub("", "align")
    mn_deffmt     = pub("", "defaultTextFormat")
    mn_filters    = pub("", "filters")
    mn_hitdis     = pub("", "setHitTestDisable")
    mn_x          = pub("", "x")
    mn_y          = pub("", "y")
    mn_addchild   = pub("", "addChild")
    mn_text       = pub("", "text")

    # String literals
    s_empty     = add_str("")
    s_assert    = add_str("Assert")
    s_err_pfx   = add_str("PTT err: ")
    s_injector  = add_str("com.gravity.framework.core.inject.GInjector")
    s_stgctrl   = add_str("com.gravity.framework.core.IStageController")
    s_hud       = add_str("hud")
    s_mcminimap = add_str("mcMinimap")
    s_font      = add_str("$Body")
    s_center    = add_str("center")
    s_getdesc   = add_str("Global.GetAbilityDescription")
    s_modname   = add_str("modifier_DG_ParasiteTimer")
    s_prefix    = add_str("dgpara ")
    s_lt        = add_str("<")
    s_gt        = add_str(">")
    s_colon     = add_str(":")
    s_colon0    = add_str(":0")

    def enc_method(param_mns, ret_mn):
        b = bytearray()
        b += write_u30(len(param_mns))
        b += write_u30(ret_mn)
        for pmn in param_mns:
            b += write_u30(pmn)
        b += write_u30(0)  # name
        b.append(0)        # flags = 0
        return bytes(b)

    # Method table (indices 0..6):
    #   0: cinit()
    #   1: iinit()
    #   2: onFrame(e:Event):void
    #   3: findMini(root:DisplayObjectContainer, maxDepth:int, wantHud:Boolean):DisplayObjectContainer
    #   4: attach(m:DisplayObjectContainer):void
    #   5: frame():void
    #   6: sinit()
    methods = [
        enc_method([], 0),
        enc_method([], 0),
        enc_method([mn_evt], mn_void),
        enc_method([mn_doc, mn_int, mn_bool], mn_doc),
        enc_method([mn_doc], mn_void),
        enc_method([], mn_void),
        enc_method([], 0),
    ]

    # --- Method 0: cinit() ---
    cinit_code = bytes([0xD0, 0x30, 0x47])  # getlocal_0; pushscope; returnvoid

    # --- Method 1: iinit() ---
    ii = Avm2Asm()
    ii.op(0xD0); ii.op(0x30)                             # getlocal_0; pushscope
    ii.op(0xD0); ii.op(0x49, 0)                          # constructsuper 0
    ii.op(0xD0); ii.op(0x27); ii.op(0x61, mn_mouse)      # this.mouseEnabled = false
    ii.op(0xD0); ii.op(0x27); ii.op(0x61, mn_mousech)    # this.mouseChildren = false
    ii.op(0xD0); ii.op(0x5D, mn_gettimer); ii.op(0x46, mn_gettimer, 0); ii.op(0x73); ii.op(0x61, mn_s_t0)
    ii.op(0xD0); ii.op(0x2D, 1); ii.op(0x61, mn_s_lastwalk)   # -10000
    ii.op(0xD0); ii.op(0x2D, 1); ii.op(0x61, mn_s_lastask)    # -10000
    ii.op(0xD0); ii.op(0x2C, s_empty); ii.op(0x61, mn_s_lasttxt)
    ii.op(0xD0)
    ii.op(0x60, mn_evt); ii.op(0x66, mn_enterframe)
    ii.op(0xD0); ii.op(0x66, mn_m_onframe)
    ii.op(0x27); ii.pushbyte(0); ii.op(0x27)             # useCapture=false, priority=0, useWeakReference=false
    ii.op(0x4F, mn_addel, 5)
    ii.op(0x47)
    iinit_code = ii.finish()
    verify_avm2_cfg(iinit_code, "ParasiteTimerTip.iinit")

    # --- Method 2: onFrame(e:Event):void ---
    # Locals: 0=this, 1=e, 2=catchScope
    of = Avm2Asm()
    of.op(0xD0); of.op(0x30)                             # getlocal_0; pushscope
    of.op(0xD0); of.op(0x66, mn_s_off); of.branch(0x12, "try_start")
    of.op(0x47)                                          # if (off) return
    of.label("try_start")
    of.op(0xD0); of.op(0x4F, mn_m_frame, 0)              # this.frame()
    of.label("try_end")
    of.branch(0x10, "done")
    of.label("catch_target")
    of.op(0xD0); of.op(0x30)                             # restore scope
    of.op(0x5A, 0)                                       # newcatch 0
    of.op(0x2A); of.op(0xD6)                             # dup; setlocal_2
    of.op(0x2A); of.op(0x30)                             # dup; pushscope
    of.op(0x2B); of.op(0x6D, 1)                          # swap; setslot 1 (err)
    # this.errCnt = this.errCnt + 1; log once up to 10; if >= 10 disable listener
    of.op(0xD0); of.op(0xD0); of.op(0x66, mn_s_errcnt); of.pushbyte(1); of.op(0xA0); of.op(0x73); of.op(0x61, mn_s_errcnt)
    of.op(0x60, mn_ei); of.op(0x2C, s_assert)
    of.op(0x2C, s_err_pfx); of.op(0xD2); of.op(0x6C, 1); of.op(0xA0)
    of.op(0x4F, mn_call, 2)
    of.op(0xD0); of.op(0x66, mn_s_errcnt); of.pushbyte(10); of.branch(0x15, "catch_exit")
    of.op(0xD0); of.op(0x26); of.op(0x61, mn_s_off)
    of.op(0xD0); of.op(0x60, mn_evt); of.op(0x66, mn_enterframe)
    of.op(0xD0); of.op(0x66, mn_m_onframe); of.op(0x27)
    of.op(0x4F, mn_remel, 3)
    of.label("catch_exit")
    of.op(0x1D)                                          # popscope
    of.op(0x08, 2)                                       # kill 2
    of.label("done")
    of.op(0x47)
    onframe_code = of.finish()
    verify_avm2_cfg(onframe_code, "ParasiteTimerTip.onFrame")
    onframe_tail = (
        write_u30(1)
        + write_u30(of.labels["try_start"])
        + write_u30(of.labels["try_end"])
        + write_u30(of.labels["catch_target"])
        + write_u30(mn_err)
        + write_u30(mn_err_var)
        + write_u30(0)
    )

    # --- Method 3: findMini(root:DisplayObjectContainer, maxDepth:int, wantHud:Boolean):DisplayObjectContainer ---
    # Locals: 0=this, 1=root, 2=maxDepth, 3=wantHud, 4=q, 5=dq, 6=qi, 7=visited, 8=cur, 9=d, 10=n, 11=i, 12=ch
    fm = Avm2Asm()
    fm.op(0xD0); fm.op(0x30)
    fm.op(0xD1); fm.op(0x56, 1); fm.op(0x80, mn_arr_t); fm.op(0x63, 4)   # q = [root]
    fm.pushbyte(0); fm.op(0x56, 1); fm.op(0x80, mn_arr_t); fm.op(0x63, 5) # dq = [0]
    fm.pushbyte(0); fm.op(0x73); fm.op(0x63, 6)                          # qi = 0
    fm.pushbyte(0); fm.op(0x73); fm.op(0x63, 7)                          # visited = 0
    fm.branch(0x10, "outer_cond")

    fm.label("outer_body")
    fm.op(0x09)                                                          # label (backward jump target)
    fm.op(0x62, 4); fm.op(0x62, 6); fm.op(0x66, mn_arr); fm.op(0x60, mn_doc); fm.op(0x87); fm.op(0x80, mn_doc); fm.op(0x63, 8)
    fm.op(0x62, 5); fm.op(0x62, 6); fm.op(0x66, mn_arr); fm.op(0x73); fm.op(0x63, 9)
    fm.op(0x62, 6); fm.pushbyte(1); fm.op(0xA0); fm.op(0x73); fm.op(0x63, 6)  # qi++
    fm.op(0x62, 8); fm.op(0x20); fm.branch(0x13, "outer_cond")                # if (cur == null) continue
    fm.op(0x62, 8); fm.op(0x66, mn_numch); fm.op(0x73); fm.op(0x63, 10)       # n = cur.numChildren
    fm.pushbyte(0); fm.op(0x73); fm.op(0x63, 11)                              # i = 0
    fm.branch(0x10, "inner_cond")

    fm.label("inner_body")
    fm.op(0x09)                                                          # label (backward jump target)
    fm.op(0x62, 8); fm.op(0x62, 11); fm.op(0x46, mn_getch, 1); fm.op(0x80, mn_disp); fm.op(0x63, 12)
    fm.op(0x62, 12); fm.op(0x20); fm.branch(0x13, "inner_next")          # if (ch == null) continue
    fm.op(0x62, 7); fm.pushbyte(1); fm.op(0xA0); fm.op(0x73); fm.op(0x63, 7)  # visited++
    fm.op(0x62, 12); fm.op(0x60, mn_doc); fm.op(0xB3); fm.branch(0x12, "inner_next")  # !(ch is DisplayObjectContainer)
    # Branch on wantHud
    fm.op(0xD3); fm.branch(0x12, "check_mini")
    # wantHud: ch.name == "hud"
    fm.op(0x62, 12); fm.op(0x66, mn_name); fm.op(0x2C, s_hud); fm.branch(0x14, "maybe_push")
    fm.op(0x62, 12); fm.op(0x60, mn_doc); fm.op(0x87); fm.op(0x48)       # return ch as DisplayObjectContainer

    fm.label("check_mini")
    # !wantHud: (ch as DisplayObjectContainer).getChildByName("mcMinimap") != null
    fm.op(0x62, 12); fm.op(0x60, mn_doc); fm.op(0x87); fm.op(0x2C, s_mcminimap); fm.op(0x46, mn_getchname, 1)
    fm.op(0x20); fm.branch(0x13, "maybe_push")
    fm.op(0x62, 12); fm.op(0x60, mn_doc); fm.op(0x87); fm.op(0x48)       # return ch as DisplayObjectContainer

    fm.label("maybe_push")
    fm.op(0x62, 9); fm.pushbyte(1); fm.op(0xA0); fm.op(0xD2); fm.branch(0x18, "inner_next")  # if (d+1 >= maxDepth) skip
    fm.op(0x62, 4); fm.op(0x62, 12); fm.op(0x4F, mn_push, 1)
    fm.op(0x62, 5); fm.op(0x62, 9); fm.pushbyte(1); fm.op(0xA0); fm.op(0x73); fm.op(0x4F, mn_push, 1)

    fm.label("inner_next")
    fm.op(0x62, 11); fm.pushbyte(1); fm.op(0xA0); fm.op(0x73); fm.op(0x63, 11)  # i++
    fm.label("inner_cond")
    fm.op(0x62, 11); fm.op(0x62, 10); fm.branch(0x18, "outer_cond")             # if (i >= n) break inner
    fm.op(0x62, 7); fm.pushshort(4000); fm.branch(0x15, "inner_body")           # if (visited < 4000) loop inner

    fm.label("outer_cond")
    fm.op(0x62, 6); fm.op(0x62, 4); fm.op(0x66, mn_length); fm.branch(0x18, "not_found")  # if (qi >= q.length) done
    fm.op(0x62, 7); fm.pushshort(4000); fm.branch(0x15, "outer_body")           # if (visited < 4000) loop outer

    fm.label("not_found")
    fm.op(0x20); fm.op(0x48)                                                    # return null
    findmini_code = fm.finish()
    verify_avm2_cfg(findmini_code, "ParasiteTimerTip.findMini")

    # --- Method 4: attach(m:DisplayObjectContainer):void ---
    # Locals: 0=this, 1=m, 2=map, 3=t, 4=fmt/iox
    at = Avm2Asm()
    at.op(0xD0); at.op(0x30)
    # map = m.getChildByName("mcMinimap"); if (map == null) return
    at.op(0xD1); at.op(0x2C, s_mcminimap); at.op(0x46, mn_getchname, 1); at.op(0x80, mn_disp); at.op(0xD6)
    at.op(0xD2); at.op(0x20); at.branch(0x13, "ret_att")
    at.op(0xD0); at.op(0xD1); at.op(0x61, mn_s_mini)
    at.op(0xD0); at.op(0xD2); at.op(0x61, mn_s_mcmap)

    # t = new TextField()
    at.op(0x5D, mn_tf); at.op(0x4A, mn_tf, 0); at.op(0x80, mn_tf); at.op(0xD7)
    at.op(0xD3); at.op(0x26);     at.op(0x61, mn_embed)
    at.op(0xD3); at.op(0x27);     at.op(0x61, mn_mouse)
    at.op(0xD3); at.op(0x27);     at.op(0x61, mn_select)
    at.op(0xD3); at.pushbyte(56); at.op(0x61, mn_width)
    at.op(0xD3); at.pushbyte(20); at.op(0x61, mn_height)
    at.op(0xD3); at.op(0x2F, 2);  at.op(0x61, mn_alpha)
    at.op(0xD3); at.op(0x27);     at.op(0x61, mn_visible)

    # fmt = new TextFormat("$Body", 12, 0xFFFFFF, true); fmt.align = "center"; t.defaultTextFormat = fmt
    at.op(0x5D, mn_fmt); at.op(0x2C, s_font); at.pushbyte(12); at.op(0x2E, 1); at.op(0x26)
    at.op(0x4A, mn_fmt, 4); at.op(0x80, mn_fmt); at.op(0x63, 4)
    at.op(0x62, 4); at.op(0x2C, s_center); at.op(0x61, mn_align)
    at.op(0xD3); at.op(0x62, 4); at.op(0x61, mn_deffmt)

    # t.filters = [new GlowFilter(0x000000, 1.0, 2, 2, 5)]
    at.op(0xD3)
    at.op(0x5D, mn_glow); at.op(0x2E, 2); at.op(0x2F, 1)
    at.pushbyte(2); at.pushbyte(2); at.pushbyte(5)
    at.op(0x4A, mn_glow, 5); at.op(0x56, 1)
    at.op(0x61, mn_filters)

    # scaleform.gfx.InteractiveObjectEx.setHitTestDisable(t, true)
    at.op(0x60, mn_ioex); at.op(0xD3); at.op(0x26); at.op(0x4F, mn_hitdis, 2)

    # Center over mcMinimap (260x260 -> +102, +120) and add on top of mini
    at.op(0xD3); at.op(0xD2); at.op(0x66, mn_x); at.pushbyte(102); at.op(0xA0); at.op(0x61, mn_x)
    at.op(0xD3); at.op(0xD2); at.op(0x66, mn_y); at.pushbyte(120); at.op(0xA0); at.op(0x61, mn_y)
    at.op(0xD1); at.op(0xD3); at.op(0x4F, mn_addchild, 1)
    at.op(0xD0); at.op(0xD3); at.op(0x61, mn_s_tf)
    at.op(0xD0); at.op(0x2C, s_empty); at.op(0x61, mn_s_lasttxt)
    at.op(0xD0); at.op(0x2D, 1); at.op(0x61, mn_s_lastask)
    at.label("ret_att")
    at.op(0x47)
    attach_code = at.finish()
    verify_avm2_cfg(attach_code, "ParasiteTimerTip.attach")

    # --- Method 5: frame():void ---
    # Locals: 0=this, 1=now, 2=tmp1, 3=tmp2, 4=s, 5=idx, 6=secs, 7=mins, 8=rem, 9=out, 10=t
    fr = Avm2Asm()
    fr.op(0xD0); fr.op(0x30)
    # now = int(getTimer())
    fr.op(0x5D, mn_gettimer); fr.op(0x46, mn_gettimer, 0); fr.op(0x73); fr.op(0xD5)
    # Wait 5000 ms after boot (matching RoleVimTip.START_MS) so Gravity DI is initialized
    fr.op(0xD1); fr.op(0xD0); fr.op(0x66, mn_s_t0); fr.op(0xA1); fr.pushshort(5000); fr.branch(0x15, "ret_fr")

    # If this.mini != null -> skip_find
    fr.op(0xD0); fr.op(0x66, mn_s_mini); fr.op(0x20); fr.branch(0x14, "have_mini")
    # Walk throttle: 500 ms
    fr.op(0xD1); fr.op(0xD0); fr.op(0x66, mn_s_lastwalk); fr.op(0xA1); fr.pushshort(500); fr.branch(0x15, "ret_fr")
    fr.op(0xD0); fr.op(0xD1); fr.op(0x61, mn_s_lastwalk)

    # Ensure stageRef directly via getDefinitionByName(GInjector).getInstance(IStageController).stage
    # (Matches RoleVimTip; avoids Scaleform's broken ApplicationDomain.currentDomain -> SystemDomain bug!)
    fr.op(0xD0); fr.op(0x66, mn_s_stage); fr.op(0x20); fr.branch(0x14, "have_stage")
    fr.op(0x5D, mn_getdef); fr.op(0x2C, s_injector); fr.op(0x46, mn_getdef, 1); fr.op(0xD6)       # tmp1 = GInjector
    fr.op(0xD2); fr.op(0x20); fr.branch(0x13, "ret_fr")
    fr.op(0x5D, mn_getdef); fr.op(0x2C, s_stgctrl); fr.op(0x46, mn_getdef, 1); fr.op(0x60, mn_cls_t); fr.op(0x87); fr.op(0xD7)  # tmp2 = IStageController
    fr.op(0xD3); fr.op(0x20); fr.branch(0x13, "ret_fr")
    fr.op(0xD2); fr.op(0xD3); fr.op(0x46, mn_getinst, 1); fr.op(0xD6)                             # tmp1 = sc
    fr.op(0xD2); fr.op(0x20); fr.branch(0x13, "ret_fr")
    fr.op(0xD2); fr.op(0x66, mn_stage); fr.op(0x20); fr.branch(0x13, "ret_fr")
    fr.op(0xD0); fr.op(0xD2); fr.op(0x66, mn_stage); fr.op(0x60, mn_stg); fr.op(0x87); fr.op(0x61, mn_s_stage)

    fr.label("have_stage")
    # hud = findMini(stageRef, 4, true)
    fr.op(0xD0); fr.op(0xD0); fr.op(0x66, mn_s_stage); fr.pushbyte(4); fr.op(0x26); fr.op(0x46, mn_m_findmini, 3); fr.op(0xD6)
    fr.op(0xD2); fr.op(0x20); fr.branch(0x13, "ret_fr")
    # m = findMini(hud, 6, false)
    fr.op(0xD0); fr.op(0xD2); fr.op(0x60, mn_doc); fr.op(0x87); fr.pushbyte(6); fr.op(0x27); fr.op(0x46, mn_m_findmini, 3); fr.op(0xD7)
    fr.op(0xD3); fr.op(0x20); fr.branch(0x13, "ret_fr")
    fr.op(0xD0); fr.op(0xD3); fr.op(0x60, mn_doc); fr.op(0x87); fr.op(0x4F, mn_m_attach, 1)
    fr.op(0xD0); fr.op(0x66, mn_s_mini); fr.op(0x20); fr.branch(0x13, "ret_fr")

    fr.label("have_mini")
    # Check if match ended (mini.stage == null) -> detach cleanly
    fr.op(0xD0); fr.op(0x66, mn_s_mini); fr.op(0x66, mn_stage); fr.op(0x20); fr.branch(0x14, "still_on_stage")
    fr.op(0xD0); fr.op(0x20); fr.op(0x61, mn_s_mini)
    fr.op(0xD0); fr.op(0x20); fr.op(0x61, mn_s_mcmap)
    fr.op(0xD0); fr.op(0x20); fr.op(0x61, mn_s_tf)
    fr.op(0xD0); fr.op(0x2C, s_empty); fr.op(0x61, mn_s_lasttxt)
    fr.op(0x47)

    fr.label("still_on_stage")
    # Poll throttle: 250 ms
    fr.op(0xD1); fr.op(0xD0); fr.op(0x66, mn_s_lastask); fr.op(0xA1); fr.pushshort(250); fr.branch(0x15, "ret_fr")
    fr.op(0xD0); fr.op(0xD1); fr.op(0x61, mn_s_lastask)

    # t = this.tf; if (t == null || this.mcMap == null) return
    fr.op(0xD0); fr.op(0x66, mn_s_tf); fr.op(0x80, mn_tf); fr.op(0x63, 10)
    fr.op(0x62, 10); fr.op(0x20); fr.branch(0x13, "ret_fr")
    fr.op(0xD0); fr.op(0x66, mn_s_mcmap); fr.op(0x20); fr.branch(0x13, "ret_fr")

    # Keep centered over mcMinimap (handles SwapCorners!)
    fr.op(0x62, 10); fr.op(0xD0); fr.op(0x66, mn_s_mcmap); fr.op(0x66, mn_x); fr.pushbyte(102); fr.op(0xA0); fr.op(0x61, mn_x)
    fr.op(0x62, 10); fr.op(0xD0); fr.op(0x66, mn_s_mcmap); fr.op(0x66, mn_y); fr.pushbyte(120); fr.op(0xA0); fr.op(0x61, mn_y)

    # raw = ExternalInterface.call("Global.GetAbilityDescription", "modifier_DG_ParasiteTimer")
    fr.op(0x60, mn_ei); fr.op(0x2C, s_getdesc); fr.op(0x2C, s_modname); fr.op(0x46, mn_call, 2)
    fr.op(0x2A); fr.op(0x20); fr.branch(0x13, "pop_hide")
    fr.op(0x5D, mn_str); fr.op(0x2B); fr.op(0x46, mn_str, 1); fr.op(0x85); fr.op(0x63, 4)

    # idx = s.indexOf("dgpara "); if (idx < 0) -> do_hide
    fr.op(0x62, 4); fr.op(0x2C, s_prefix); fr.op(0x46, mn_indexof, 1); fr.op(0x73); fr.op(0x63, 5)
    fr.op(0x62, 5); fr.pushbyte(0); fr.branch(0x15, "do_hide")
    # s = s.substring(idx + 7)
    fr.op(0x62, 4); fr.op(0x62, 5); fr.pushbyte(7); fr.op(0xA0); fr.op(0x46, mn_substr, 1); fr.op(0x85); fr.op(0x63, 4)

    # Defensive: if s.charAt(0) == "<", skip past first ">"
    fr.op(0x62, 4); fr.pushbyte(0); fr.op(0x46, mn_charat, 1); fr.op(0x2C, s_lt); fr.branch(0x14, "parse_num")
    fr.op(0x62, 4); fr.op(0x2C, s_gt); fr.op(0x46, mn_indexof, 1); fr.op(0x73); fr.op(0x63, 5)
    fr.op(0x62, 5); fr.pushbyte(0); fr.branch(0x15, "do_hide")
    fr.op(0x62, 4); fr.op(0x62, 5); fr.pushbyte(1); fr.op(0xA0); fr.op(0x46, mn_substr, 1); fr.op(0x85); fr.op(0x63, 4)

    fr.label("parse_num")
    fr.op(0x5D, mn_parseint); fr.op(0x62, 4); fr.pushbyte(10); fr.op(0x46, mn_parseint, 2); fr.op(0x73); fr.op(0x63, 6)
    fr.op(0x62, 6); fr.pushbyte(0); fr.branch(0x16, "do_hide")

    # mins = int(secs / 60); rem = secs - mins * 60
    fr.op(0x62, 6); fr.pushbyte(60); fr.op(0xA3); fr.op(0x73); fr.op(0x63, 7)
    fr.op(0x62, 6); fr.op(0x62, 7); fr.pushbyte(60); fr.op(0xA2); fr.op(0xA1); fr.op(0x73); fr.op(0x63, 8)

    # Format "M:SS"
    fr.op(0x62, 8); fr.pushbyte(10); fr.branch(0x15, "pad_zero")
    fr.op(0x5D, mn_str); fr.op(0x62, 7); fr.op(0x46, mn_str, 1)
    fr.op(0x2C, s_colon); fr.op(0xA0)
    fr.op(0x5D, mn_str); fr.op(0x62, 8); fr.op(0x46, mn_str, 1)
    fr.op(0xA0); fr.op(0x85); fr.op(0x63, 9)
    fr.branch(0x10, "apply_text")

    fr.label("pad_zero")
    fr.op(0x5D, mn_str); fr.op(0x62, 7); fr.op(0x46, mn_str, 1)
    fr.op(0x2C, s_colon0); fr.op(0xA0)
    fr.op(0x5D, mn_str); fr.op(0x62, 8); fr.op(0x46, mn_str, 1)
    fr.op(0xA0); fr.op(0x85); fr.op(0x63, 9)

    fr.label("apply_text")
    fr.op(0x62, 9); fr.op(0xD0); fr.op(0x66, mn_s_lasttxt); fr.branch(0x14, "do_show")
    fr.op(0x62, 10); fr.op(0x66, mn_visible); fr.branch(0x11, "ret_fr")

    fr.label("do_show")
    fr.op(0xD0); fr.op(0x62, 9); fr.op(0x61, mn_s_lasttxt)
    fr.op(0x62, 10); fr.op(0x62, 9); fr.op(0x61, mn_text)
    fr.op(0x62, 10); fr.op(0x26); fr.op(0x61, mn_visible)
    fr.op(0x47)

    fr.label("pop_hide")
    fr.op(0x29)
    fr.label("do_hide")
    fr.op(0xD0); fr.op(0x66, mn_s_lasttxt); fr.op(0x2C, s_empty); fr.branch(0x14, "clear_tf")
    fr.op(0x62, 10); fr.op(0x66, mn_visible); fr.branch(0x12, "ret_fr")
    fr.label("clear_tf")
    fr.op(0xD0); fr.op(0x2C, s_empty); fr.op(0x61, mn_s_lasttxt)
    fr.op(0x62, 10); fr.op(0x2C, s_empty); fr.op(0x61, mn_text)
    fr.op(0x62, 10); fr.op(0x27); fr.op(0x61, mn_visible)

    fr.label("ret_fr")
    fr.op(0x47)
    frame_code = fr.finish()
    verify_avm2_cfg(frame_code, "ParasiteTimerTip.frame")

    # --- Method 6: sinit() (exact mxmlc MovieClip subclass initializer) ---
    si = Avm2Asm()
    si.op(0xD0); si.op(0x30)                             # getlocal_0; pushscope
    si.op(0x65, 0)                                       # getscopeobject 0
    for base_mn in (mn_obj, mn_evd, mn_disp, mn_io, mn_doc, mn_spr, mn_mc):
        si.op(0x60, base_mn); si.op(0x30)                # getlex base; pushscope
    si.op(0x60, mn_mc); si.op(0x58, 0)                   # getlex MovieClip; newclass 0
    for _ in range(7):
        si.op(0x1D)                                      # popscope x7
    si.op(0x68, mn_self)                                 # initproperty ParasiteTimerTip
    si.op(0x47)                                          # returnvoid
    sinit_code = si.finish()

    # Assemble ABC binary
    out = bytearray()
    out += struct.pack("<HH", 16, 46)                    # minor=16, major=46
    out += write_u30(len(ints) + 1)
    for v in ints:
        out += write_s32(v)
    out += write_u30(len(uints) + 1)
    for v in uints:
        out += write_u30(v)
    out += write_u30(len(doubles) + 1)
    for d in doubles:
        out += d
    out += write_u30(len(strings) + 1)
    for s in strings:
        out += write_u30(len(s)) + s
    out += write_u30(len(namespaces) + 1)
    for k, ni in namespaces:
        out.append(k)
        out += write_u30(ni)
    out += write_u30(len(ns_sets) + 1)
    for items in ns_sets:
        out += write_u30(len(items))
        for ni in items:
            out += write_u30(ni)
    out += write_u30(len(multinames) + 1)
    for k, pl in multinames:
        out.append(k)
        if k == 0x07:
            out += write_u30(pl[0]) + write_u30(pl[1])
        elif k == 0x1B:
            out += write_u30(pl[0])

    # methods
    out += write_u30(len(methods))
    for m in methods:
        out += m
    # metadata = 0
    out += write_u30(0)

    # instances (1: ParasiteTimerTip extends MovieClip)
    out += write_u30(1)
    out += write_u30(mn_self)
    out += write_u30(mn_mc)
    out.append(0x09)                                     # Sealed | ProtectedNs
    out += write_u30(ns_prot_self)
    out += write_u30(0)                                  # interface_count = 0
    out += write_u30(1)                                  # iinit = method 1
    inst_traits = [
        # Slots: (name_mn, type_mn)
        (0, mn_s_off,      mn_bool),
        (0, mn_s_errcnt,   mn_int),
        (0, mn_s_t0,       mn_int),
        (0, mn_s_stage,    mn_stg),
        (0, mn_s_lastwalk, mn_int),
        (0, mn_s_lastask,  mn_int),
        (0, mn_s_mini,     mn_doc),
        (0, mn_s_mcmap,    mn_disp),
        (0, mn_s_tf,       mn_tf),
        (0, mn_s_lasttxt,  mn_str),
        # Methods: (name_mn, method_idx)
        (1, mn_m_onframe,  2),
        (1, mn_m_findmini, 3),
        (1, mn_m_attach,   4),
        (1, mn_m_frame,    5),
    ]
    out += write_u30(len(inst_traits))
    for kind, nm, arg in inst_traits:
        out += write_u30(nm)
        out.append(kind)
        if kind == 0:
            out += write_u30(0) + write_u30(arg) + write_u30(0)
        else:
            out += write_u30(0) + write_u30(arg)

    # classes (1)
    out += write_u30(0)                                  # cinit = method 0
    out += write_u30(0)                                  # 0 static traits

    # scripts (1)
    out += write_u30(1)
    out += write_u30(6)                                  # sinit = method 6
    out += write_u30(1)                                  # 1 trait: Trait_Class ParasiteTimerTip
    out += write_u30(mn_self) + bytes([0x04]) + write_u30(1) + write_u30(0)

    # method bodies (7)
    bodies = [
        (0, 1,  1,  9, 10, cinit_code,    b"\x00\x00"),
        (1, 7,  1, 10, 11, iinit_code,    b"\x00\x00"),
        (2, 6,  3, 10, 13, onframe_code,  onframe_tail),
        (3, 6, 13, 10, 11, findmini_code, b"\x00\x00"),
        (4, 8,  5, 10, 11, attach_code,   b"\x00\x00"),
        (5, 8, 11, 10, 11, frame_code,    b"\x00\x00"),
        (6, 2,  1,  1,  9, sinit_code,    b"\x00\x00"),
    ]
    out += write_u30(len(bodies))
    for mi, ms, lc, isd, msd, code, tail in bodies:
        out += write_u30(mi) + write_u30(ms) + write_u30(lc) + write_u30(isd) + write_u30(msd)
        out += write_u30(len(code)) + code + tail

    abc_bytes = bytes(out)
    # Round-trip structural validation via ABCFile!
    parsed = ABCFile(abc_bytes)
    assert parsed.to_bytes() == abc_bytes, "ParasiteTimerTip ABC round-trip mismatch!"
    return abc_bytes


def build_parasite_timer_tags(char_id: int = 2005, depth: int = 2005):
    """Build the 4 SWF tags (DefineSprite, DoABC2, SymbolClass, PlaceObject3) matching RoleVimTip (2004)."""
    abc_bytes = build_parasite_timer_abc()
    # DefineSprite: charID, frameCount=1, ShowFrame (0x0040), End (0x0000)
    sprite_td = struct.pack("<HHHH", char_id, 1, 0x0040, 0x0000)
    # DoABC2: flags=1 (lazy init), name="parasitetimertip\0", abc
    doabc_td = struct.pack("<I", 1) + b"parasitetimertip\x00" + abc_bytes
    # SymbolClass: count=1, (charID, "ParasiteTimerTip\0")
    sym_td = struct.pack("<HH", 1, char_id) + b"ParasiteTimerTip\x00"
    # PlaceObject3: flags1=0x06 (HasCharacter|HasMatrix), flags2=0x00, depth, charID, identity matrix (0x00)
    place_td = bytes([0x06, 0x00]) + struct.pack("<HH", depth, char_id) + b"\x00"
    return [
        [39, sprite_td, False],
        [82, doabc_td,  True],
        [76, sym_td,    False],
        [70, place_td,  False],
    ], len(abc_bytes)


# ---------------------------------------------------------------------------
# SWF / GFX tag rebuilder
# ---------------------------------------------------------------------------
def parse_swf(gfx_bytes: bytes):
    sig = gfx_bytes[:3]
    ver = gfx_bytes[3]
    body = zlib.decompress(gfx_bytes[8:]) if sig == b"CFX" else gfx_bytes[8:]
    nbits = body[0] >> 3
    hdr_end = (5 + 4 * nbits + 7) // 8 + 4
    swf_header = body[:hdr_end]
    pos = hdr_end
    tags = []
    while pos < len(body):
        hdr = struct.unpack_from("<H", body, pos)[0]; pos += 2
        tt = hdr >> 6
        tl = hdr & 0x3F
        is_long = (tl == 0x3F)
        if is_long:
            tl = struct.unpack_from("<I", body, pos)[0]; pos += 4
        td = body[pos:pos + tl]; pos += tl
        tags.append([tt, td, is_long])
        if tt == 0:
            break
    return ver, swf_header, tags


def rebuild_swf(ver: int, swf_header: bytes, tags) -> bytes:
    body = bytearray(swf_header)
    for tt, td, is_long in tags:
        tl = len(td)
        if tl >= 0x3F or is_long:
            body += struct.pack("<HI", (tt << 6) | 0x3F, tl)
        else:
            body += struct.pack("<H", (tt << 6) | tl)
        body += td
    uncomp_len = len(body) + 8
    comp = zlib.compress(bytes(body), 9)
    return b"CFX" + bytes([ver]) + struct.pack("<I", uncomp_len) + comp


def snap_read(sp: str, entry_name: str) -> bytes:
    s = snap.Snap(sp)
    for e in s.entries:
        if e.name == entry_name:
            return s.read(e)
    raise KeyError(f"{entry_name} not in {sp}")


def patch_lobby_chat_window(abc: ABCFile, class_name: str):
    """Add /allchat alias -> ChatChannels.LOBBY (keeping [lobby] display name) in lobby chat windows."""
    inst = abc.find_instance("maxis.chat.windows", class_name)
    assert inst is not None, f"{class_name} not found"

    mi = None
    m_label = "iinit"
    try:
        mi_rc = abc.find_method_idx(inst, "RegisterCommands")
        b_rc = abc.find_body(mi_rc)
        pos = 0
        while pos < len(b_rc["code"]):
            op, nxt, _ = step_avm2_insn(b_rc["code"], pos)
            if op in (0x46, 0x4F):
                val, _ = read_u30(b_rc["code"], pos + 1)
                m = abc.mn_info(val)
                if m and len(m) > 3 and m[3] == "AliasChannel":
                    mi = mi_rc
                    m_label = "RegisterCommands"
                    break
            pos = nxt
    except KeyError:
        pass
    if mi is None:
        mi = inst["iinit"]

    body = abc.find_body(mi)
    assert body["exc_count"] == 0 and body["code"][-1] == 0x47
    code = bytes(body["code"])
    orig_len = len(code)

    mn_alias_ch = None
    mn_ch_cls = None
    mn_ch_lobby = None
    pos = 0
    while pos < len(code):
        op, nxt, _ = step_avm2_insn(code, pos)
        if op in (0x46, 0x4F, 0x60, 0x5D, 0x66):
            val, _ = read_u30(code, pos + 1)
            m = abc.mn_info(val)
            if m and len(m) > 3:
                if m[3] == "AliasChannel" and op in (0x46, 0x4F):
                    mn_alias_ch = val
                elif m[3] == "ChatChannels" and op in (0x60, 0x5D, 0x66):
                    mn_ch_cls = val
                elif m[3] == "LOBBY" and op == 0x66:
                    mn_ch_lobby = val
        pos = nxt
    assert mn_alias_ch and mn_ch_cls and mn_ch_lobby, f"{class_name}.{m_label}: missing AliasChannel/ChatChannels/LOBBY"

    la = Avm2Asm()
    la.op(0xD0)                                         # this
    la.op(0x2C, abc.ensure_string("allchat"))           # "allchat"
    la.op(0x60, mn_ch_cls); la.op(0x66, mn_ch_lobby)    # ChatChannels.LOBBY
    la.op(0x2C, abc.ensure_string(""))                  # "" (unused 3rd arg of AliasChannel)
    la.op(0x4F, mn_alias_ch, 3)                         # this.AliasChannel("allchat", ChatChannels.LOBBY, "")

    new_code = insert_avm2_block(code, len(code) - 1, la.finish())
    verify_avm2_cfg(new_code, f"{class_name}.{m_label}")
    body["code"] = new_code
    body["max_stack"] = max(body["max_stack"], 5)
    return m_label, (orig_len, len(new_code))


def patch_suppress_team_sync(abc: ABCFile, class_name: str):
    """Drop Dawngate Reborn internal team-chat protocol messages (~DS|..., ~DQ, ~DP|...) in non-GameChatWindow
    OnTeamMessage(channelId, persona, message) handlers so hidden lobby/base chat windows never append them
    or play Play_UI_chat during matches."""
    inst = abc.find_instance("maxis.chat.windows", class_name)
    mi_tm = abc.find_method_idx(inst, "OnTeamMessage")
    b_tm = abc.find_body(mi_tm)
    assert b_tm["local_count"] >= 4, f"{class_name}.OnTeamMessage unexpected local_count={b_tm['local_count']}"
    assert b_tm["exc_count"] == 0, f"{class_name}.OnTeamMessage has exception handlers"

    mn_indexof = abc.ensure_qname(0x08, "http://adobe.com/AS3/2006/builtin", "indexOf")
    ins_pt = find_prologue_insert_point(b_tm["code"])
    a = Avm2Asm()
    a.op(0xD3)                                    # getlocal_3 (message)
    a.op(0x20)                                    # pushnull
    a.branch(0x13, "keep_tm")                     # ifeq keep_tm
    a.op(0xD3)                                    # getlocal_3 (message)
    a.op(0x2C, abc.ensure_string("~D"))           # pushstring "~D"
    a.op(0x46, mn_indexof, 1)                     # callproperty AS3::indexOf(1) -> [idx]
    a.pushbyte(0)                                 # pushbyte 0
    a.branch(0x14, "keep_tm")                     # ifne keep_tm
    a.op(0x47)                                    # returnvoid
    a.label("keep_tm")

    old_len = len(b_tm["code"])
    b_tm["code"] = insert_avm2_block(b_tm["code"], ins_pt, a.finish())
    verify_avm2_cfg(b_tm["code"], f"{class_name}.OnTeamMessage")
    b_tm["max_stack"] = max(b_tm["max_stack"], 4)
    return (old_len, len(b_tm["code"]))


def patch_custom_lobby_invite(abc: ABCFile):
    """Allow non-host members in Custom/Practice lobbies to see and click the INVITE button.
    In CustomGameLobbyView.updateButtonState:
      - inviteButtonProxy.visible = true            (was _isAdmin)
      - inviteButtonProxy.enabled = !_isRosterLocked (was _isAdmin && !_isRosterLocked)
    Start and Balance buttons remain strictly _isAdmin-only."""
    inst = next((c for c in abc.instances if abc.mn_info(c["name_mn"]) and abc.mn_info(c["name_mn"])[3] == "CustomGameLobbyView"), None)
    assert inst is not None, "CustomGameLobbyView not found"
    mi = abc.find_method_idx(inst, "updateButtonState")
    b = abc.find_body(mi)
    code = bytearray(b["code"])
    p = 0
    prev_prop = None
    patched = 0
    while p < len(code):
        op, nxt, _ = step_avm2_insn(code, p)
        if op == 0x66:
            idx, _ = read_u30(code, p + 1)
            info = abc.mn_info(idx)
            name = info[3] if info and len(info) >= 4 else None
            if name == "inviteButtonProxy":
                prev_prop = "inviteButtonProxy"
            elif name == "_isAdmin" and prev_prop == "inviteButtonProxy":
                # Immediately preceded by getlocal_0 (0xD0)
                assert p > 0 and code[p - 1] == 0xD0, f"expected getlocal_0 before _isAdmin at {p}"
                span = nxt - (p - 1)
                assert span >= 1
                code[p - 1] = 0x26  # pushtrue
                for k in range(p, nxt):
                    code[k] = 0x02  # nop
                patched += 1
                prev_prop = None
            else:
                prev_prop = None
        elif op != 0xD0:
            prev_prop = None
        p = nxt
    assert patched == 2, f"CustomGameLobbyView.updateButtonState: expected 2 inviteButtonProxy _isAdmin gates, patched {patched}"
    new_code = bytes(code)
    verify_avm2_cfg(new_code, "CustomGameLobbyView.updateButtonState")
    b["code"] = new_code
    return patched


def patch_pvp_lobby_invite(abc: ABCFile):
    """Allow non-leader members in Versus/Practice group lobbies to see the ADD PLAYERS button.
    In PVPLobby.drawIsLeader:
      - mcAddPlayersBtn.visible = true (was mbIsLeader)
    Start Match and Cancel Find buttons remain strictly mbIsLeader-only."""
    inst = next((c for c in abc.instances if abc.mn_info(c["name_mn"]) and abc.mn_info(c["name_mn"])[3] == "PVPLobby"), None)
    assert inst is not None, "PVPLobby not found"
    mi = abc.find_method_idx(inst, "drawIsLeader")
    b = abc.find_body(mi)
    code = bytearray(b["code"])
    p = 0
    prev_prop = None
    patched = 0
    while p < len(code):
        op, nxt, _ = step_avm2_insn(code, p)
        if op == 0x66:
            idx, _ = read_u30(code, p + 1)
            info = abc.mn_info(idx)
            name = info[3] if info and len(info) >= 4 else None
            if name == "mcAddPlayersBtn":
                prev_prop = "mcAddPlayersBtn"
            elif name == "mbIsLeader" and prev_prop == "mcAddPlayersBtn":
                assert p > 0 and code[p - 1] == 0xD0, f"expected getlocal_0 before mbIsLeader at {p}"
                code[p - 1] = 0x26  # pushtrue
                for k in range(p, nxt):
                    code[k] = 0x02  # nop
                patched += 1
                prev_prop = None
            else:
                prev_prop = None
        elif op != 0xD0:
            prev_prop = None
        p = nxt
    assert patched == 1, f"PVPLobby.drawIsLeader: expected 1 mcAddPlayersBtn mbIsLeader gate, patched {patched}"
    new_code = bytes(code)
    verify_avm2_cfg(new_code, "PVPLobby.drawIsLeader")
    b["code"] = new_code
    return patched


def patch_game_helpers_invite(abc: ABCFile):
    """Allow non-admin lobby members to use /invitetogame (GameHelpers.inviteUserToGame).
    Replaces the `if (entry['isLocalPlayerAdmin'] != true) return false` branch (ifne s24)
    with `pop; pop; nop; nop` (exact 4-byte in-place replacement, balanced stack)."""
    patched = 0
    for b in abc.bodies:
        code = b["code"]
        p = 0
        seq = []  # recent (op, start, nxt, extra)
        hit = None
        while p < len(code):
            try:
                op, nxt, _ = step_avm2_insn(code, p)
            except Exception:
                break
            extra = None
            if op == 0x2C:
                idx, _ = read_u30(code, p + 1)
                extra = abc.str_at(idx)
            seq.append((op, p, nxt, extra))
            if (len(seq) >= 4
                and seq[-4][0] == 0x2C and seq[-4][3] == "isLocalPlayerAdmin"
                and seq[-3][0] == 0x66
                and seq[-2][0] == 0x26
                and seq[-1][0] == 0x14):
                hit = (seq[-1][1], seq[-1][2])
                break
            p = nxt
        if hit is not None:
            s, e = hit
            assert e - s == 4, f"expected 4-byte ifne, got {e - s}"
            out = bytearray(code)
            out[s:e] = bytes((0x29, 0x29, 0x02, 0x02))  # pop; pop; nop; nop
            new_code = bytes(out)
            verify_avm2_cfg(new_code, f"GameHelpers.inviteUserToGame(mi={b['method']})")
            b["code"] = new_code
            patched += 1
    assert patched == 1, f"GameHelpers.inviteUserToGame: expected 1 isLocalPlayerAdmin gate, patched {patched}"
    return patched


def patch_tooltip_cost_left(abc: ABCFile, label: str) -> int:
    """Move item tooltip 'Cost:' / 'Sells for:' / 'Refunds for:' text from rightLines
    (top-right) to leftLines (top-left) on the exact same line (line 1, directly below
    the item name) in ToolTipHelpers.BuildTooltipForInventoryItem and
    ToolTipHelpers.BuildTooltipForItemShopShopMoreInfo:
      tt.addLine('', costOrSell, fmt)  ->  tt.addLine(costOrSell, '', fmt)
    Swaps `pushstring ''` and `getlocal_3` (0xD3) in place with zero length change."""
    patched = 0
    for b in abc.bodies:
        code = bytearray(b["code"])
        if not (200 <= len(code) <= 650):
            continue
        p = 0
        body_hits = 0
        try:
            while p < len(code):
                op, nxt, _ = step_avm2_insn(code, p)
                if op == 0x2C and nxt < len(code) and code[nxt] == 0xD3:
                    si, _ = read_u30(code, p + 1)
                    if abc.str_at(si) == "" and nxt + 1 < len(code) and code[nxt + 1] == 0x5D:
                        mn, _ = read_u30(code, nxt + 2)
                        info = abc.mn_info(mn)
                        if info and len(info) >= 4 and info[3] == "LineFormatData":
                            push_bytes = bytes(code[p:nxt])
                            code[p] = 0xD3
                            code[p + 1:nxt + 1] = push_bytes
                            body_hits += 1
                            p = nxt + 1
                            continue
                p = nxt
        except Exception:
            continue
        if body_hits > 0:
            new_code = bytes(code)
            verify_avm2_cfg(new_code, f"{label}:method{b['method']}")
            b["code"] = new_code
            patched += body_hits
    return patched


def patch_shoprefund_leftlines(abc: ABCFile) -> int:
    """Update ShopRefund.tooltip's cache check from tip.data.rightLines to
    tip.data.leftLines now that 'Refunds for:' is placed on the left side."""
    changed = 0
    for i, s in enumerate(abc.strings):
        if s == b"rightLines":
            abc.strings[i] = b"leftLines"
            changed += 1
        elif s == "rightLines":
            abc.strings[i] = "leftLines"
            changed += 1
    return changed


def patch_itemshop_top_align(abc: ABCFile) -> bool:
    """Keep Basic, Advanced, and Legendary item columns top-aligned directly below
    their tier headers (y = mListY0) in ItemShopUI.UpdatePathDisplay instead of
    vertically centering short lists. Because _BuildPathUpTier / _BuildPathDownTier
    read list.y immediately afterward, all upgrade lines and arrows stay aligned."""
    inst = abc.find_instance("maxis.Hud", "ItemShopUI")
    if inst is None:
        return False
    mi = abc.find_method_idx(inst, "UpdatePathDisplay")
    b = abc.find_body(mi)
    code = bytearray(b["code"])
    p = 0
    prev_op = None
    prev_pos = None
    patched = 0
    while p < len(code):
        op, nxt, _ = step_avm2_insn(code, p)
        if op == 0x66 and prev_op == 0x62:
            idx, _ = read_u30(code, p + 1)
            info = abc.mn_info(idx)
            name = info[3] if info and len(info) >= 4 else None
            if name == "rowCount" and nxt < len(code) and code[nxt] == 0x0C:  # ifnlt
                # Replace `getlocal <list>; getproperty rowCount` with `pushbyte 0; nop...`
                # so `datas[i].length >= 0` is always true and `list.y = mListY0` always runs.
                span = nxt - prev_pos
                assert span >= 2, f"unexpected rowCount span {span}"
                code[prev_pos] = 0x24      # pushbyte
                code[prev_pos + 1] = 0x00  # 0
                for k in range(prev_pos + 2, nxt):
                    code[k] = 0x02         # nop
                patched += 1
        prev_op = op
        prev_pos = p
        p = nxt
    assert patched == 1, f"ItemShopUI.UpdatePathDisplay: expected 1 rowCount centering check, patched {patched}"
    new_code = bytes(code)
    verify_avm2_cfg(new_code, "ItemShopUI.UpdatePathDisplay")
    b["code"] = new_code
    return True


def patch_itemshop_path_events(abc: ABCFile) -> bool:
    """Wrap ItemShopUI.UpdatePathDisplay with synchronous 'dgPathBefore' and 'dgPathAfter' events.

    ShopInfoPing uses these hooks to temporarily remap mTierLegendPath indices when hiding
    Lightning-only Legendaries in non-Lightning games, then immediately restore the raw C++
    array on exit so C++ state and subsequent item clicks remain 100% untouched.
    """
    inst = abc.find_instance("maxis.Hud", "ItemShopUI")
    if inst is None:
        return False
    mi = abc.find_method_idx(inst, "UpdatePathDisplay")
    b = abc.find_body(mi)
    assert b["exc_count"] == 0, f"UpdatePathDisplay unexpected exc_count={b['exc_count']}"
    code = b["code"]

    insert_pos = None
    ret_positions = []
    branch_ops = {0x0C, 0x0D, 0x0E, 0x0F, 0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1A}
    branch_targets = []
    p = 0
    while p < len(code):
        op, nxt, _ = step_avm2_insn(code, p)
        assert op != 0x1B, "UpdatePathDisplay unexpected lookupswitch"
        if op == 0x68 and insert_pos is None:  # initproperty mCurrentTier
            idx, _ = read_u30(code, p + 1)
            info = abc.mn_info(idx)
            if info and len(info) >= 4 and info[3] == "mCurrentTier":
                insert_pos = nxt
        elif op == 0x47:
            ret_positions.append(p)
        elif op in branch_ops:
            rel, _ = read_s24(code, p + 1)
            branch_targets.append((p, nxt + rel))
        p = nxt

    assert insert_pos is not None, "UpdatePathDisplay: initproperty mCurrentTier not found"
    assert ret_positions == [len(code) - 1], f"UpdatePathDisplay: unexpected returnvoid positions {ret_positions}"
    assert all(insert_pos <= tgt <= len(code) - 1 for _, tgt in branch_targets), (
        f"UpdatePathDisplay: branch crosses insert_pos={insert_pos}: {branch_targets}"
    )

    mn_event = abc.ensure_qname(0x16, "flash.events", "Event")
    mn_dispatch = abc.ensure_qname(0x16, "", "dispatchEvent")

    def emit_dispatch(ev_name: str) -> bytes:
        s_idx = abc.ensure_string(ev_name)
        return (
            b"\xD0"  # getlocal_0
            + b"\x5D" + write_u30(mn_event)  # findpropstrict flash.events:Event
            + b"\x2C" + write_u30(s_idx)  # pushstring ev_name
            + b"\x4A" + write_u30(mn_event) + write_u30(1)  # constructprop Event(1)
            + b"\x4F" + write_u30(mn_dispatch) + write_u30(1)  # callpropvoid dispatchEvent(1)
        )

    pre = emit_dispatch("dgPathBefore")
    post = emit_dispatch("dgPathAfter")
    new_code = code[:insert_pos] + pre + code[insert_pos:-1] + post + code[-1:]

    # Verify every instruction boundary and branch target after splicing
    boundaries = set()
    new_targets = []
    q = 0
    while q < len(new_code):
        boundaries.add(q)
        op, nxt, _ = step_avm2_insn(new_code, q)
        if op in branch_ops:
            rel, _ = read_s24(new_code, q + 1)
            new_targets.append(nxt + rel)
        q = nxt
    assert q == len(new_code), "UpdatePathDisplay: truncated tail"
    assert all(t in boundaries for t in new_targets), f"UpdatePathDisplay: invalid branch target in {new_targets}"
    verify_avm2_cfg(new_code, "ItemShopUI.UpdatePathDisplay+events")
    b["max_stack"] = max(b["max_stack"], 3)
    b["code"] = new_code
    return True


def patch_doabc2_tag(td: bytes, do_base: bool, do_game: bool, label: str, lobby_classes=(), mute_team_sync_classes=(),
                     do_custom_invite: bool = False, do_pvp_invite: bool = False, do_helpers_invite: bool = False,
                     do_practice_chat: bool = False) -> bytes:
    flags = struct.unpack_from("<I", td, 0)[0]
    nul = td.index(0, 4)
    tname = td[4:nul].decode("latin1")
    abc_orig = td[nul + 1:]

    # 1. Verify 100% lossless zero-edit round-trip BEFORE patching!
    abc_check = ABCFile(abc_orig)
    rt = abc_check.to_bytes()
    assert rt == abc_orig, f"Round-trip mismatch on {label} ({len(rt)} vs {len(abc_orig)})"

    # 2. Apply patches
    abc = ABCFile(abc_orig)
    if do_base:
        pc_res, hp_res = patch_base_chat_window(abc)
        tm_res = patch_suppress_team_sync(abc, "BaseChatWindow")
        print(f"  [{label}] tag {tname!r}: BaseChatWindow.ProcessCommand {pc_res[0]}->{pc_res[1]} B, _OnHelp {hp_res[0]}->{hp_res[1]} B, OnTeamMessage {tm_res[0]}->{tm_res[1]} B (+2 bool slots + wheel scroll)")
    if do_game:
        g_res = patch_game_chat_window(abc)
        print(f"  [{label}] tag {tname!r}: GameChatWindow {g_res}")
    for lc in lobby_classes:
        ml, l_res = patch_lobby_chat_window(abc, lc)
        tm_res = patch_suppress_team_sync(abc, lc)
        print(f"  [{label}] tag {tname!r}: {lc}.{ml} {l_res[0]}->{l_res[1]} B (+/allchat), OnTeamMessage {tm_res[0]}->{tm_res[1]} B")
    for mc in mute_team_sync_classes:
        tm_res = patch_suppress_team_sync(abc, mc)
        print(f"  [{label}] tag {tname!r}: {mc}.OnTeamMessage {tm_res[0]}->{tm_res[1]} B (filter ~D)")
    if do_custom_invite:
        n = patch_custom_lobby_invite(abc)
        print(f"  [{label}] tag {tname!r}: CustomGameLobbyView.updateButtonState unlocked inviteButtonProxy ({n} gates)")
    if do_pvp_invite:
        n = patch_pvp_lobby_invite(abc)
        print(f"  [{label}] tag {tname!r}: PVPLobby.drawIsLeader unlocked mcAddPlayersBtn ({n} gate)")
    if do_helpers_invite:
        n = patch_game_helpers_invite(abc)
        print(f"  [{label}] tag {tname!r}: GameHelpers.inviteUserToGame unlocked non-admin invites ({n} gate)")
    if do_practice_chat:
        swaps, sc_res = patch_chat_manager_practice_lobby(abc)
        print(f"  [{label}] tag {tname!r}: ChatManager Practice Lobby Chat ({swaps} window route, SetChatContext {sc_res[0]}->{sc_res[1]} B)")

    abc_new = abc.to_bytes()
    # 3. Re-parse patched ABC to verify structural integrity!
    ABCFile(abc_new)
    return struct.pack("<I", flags) + td[4:nul + 1] + abc_new


def build_sprite_class_tags(abc_path: str, class_name: str, abc_name: str, char_id: int, depth: int):
    """Build the 4 SWF tags (DefineSprite, DoABC2, SymbolClass, PlaceObject3) from a Flex mxmlc .abc file."""
    with open(abc_path, "rb") as f:
        abc_bytes = f.read()
    # Lossless round-trip validation via ABCFile
    parsed = ABCFile(abc_bytes)
    assert parsed.to_bytes() == abc_bytes, f"{class_name} ABC round-trip mismatch!"
    sprite_td = struct.pack("<HHHH", char_id, 1, 0x0040, 0x0000)
    doabc_td = struct.pack("<I", 1) + abc_name.encode("ascii") + b"\x00" + abc_bytes
    sym_td = struct.pack("<HH", 1, char_id) + class_name.encode("ascii") + b"\x00"
    place_td = bytes([0x06, 0x00]) + struct.pack("<HH", depth, char_id) + b"\x00"
    return [
        [39, sprite_td, False],
        [82, doabc_td,  True],
        [76, sym_td,    False],
        [70, place_td,  False],
    ], len(abc_bytes)


def build_library_doabc_tag(abc_path: str, abc_name: str):
    """Build a single lazy DoABC2 library tag from a Flex mxmlc .abc file (no sprite placement)."""
    with open(abc_path, "rb") as f:
        abc_bytes = f.read()
    parsed = ABCFile(abc_bytes)
    assert parsed.to_bytes() == abc_bytes, f"{abc_name} ABC round-trip mismatch!"
    doabc_td = struct.pack("<I", 1) + abc_name.encode("ascii") + b"\x00" + abc_bytes
    return [82, doabc_td, True], len(abc_bytes)


def assert_char_id_free(tags, char_id: int, label: str) -> None:
    for tt, td, _ in tags:
        if tt in (39, 2, 22, 32, 83, 11, 37, 48, 75) and len(td) >= 2:
            cid = struct.unpack_from("<H", td, 0)[0]
            assert cid != char_id, f"{label}: charID {char_id} already exists (tag type {tt})!"


def _swf_signed_nbits(vals) -> int:
    max_abs = max((abs(v) for v in vals), default=0)
    if max_abs == 0:
        return 1
    nb = 1
    while any(v < -(1 << (nb - 1)) or v >= (1 << (nb - 1)) for v in vals):
        nb += 1
    return nb


def _swf_pack_bits(bit_pairs) -> bytes:
    buf = 0
    nb = 0
    out = bytearray()
    for val, width in bit_pairs:
        mask = (1 << width) - 1
        buf = (buf << width) | (val & mask)
        nb += width
        while nb >= 8:
            nb -= 8
            out.append((buf >> nb) & 0xFF)
            buf &= (1 << nb) - 1
    if nb > 0:
        out.append((buf << (8 - nb)) & 0xFF)
    return bytes(out)


def _swf_rect_byte_len(data: bytes, offset: int) -> int:
    nbits = data[offset] >> 3
    return (5 + 4 * nbits + 7) // 8


def _swf_matrix_byte_len(data: bytes, offset: int) -> int:
    def read_ub(bp: int, n: int):
        v = 0
        for i in range(n):
            byte = data[(bp + i) >> 3]
            v = (v << 1) | ((byte >> (7 - ((bp + i) & 7))) & 1)
        return v, bp + n

    bp = offset * 8
    has_scale, bp = read_ub(bp, 1)
    if has_scale:
        nb, bp = read_ub(bp, 5)
        bp += 2 * nb
    has_rot, bp = read_ub(bp, 1)
    if has_rot:
        nb, bp = read_ub(bp, 5)
        bp += 2 * nb
    nt, bp = read_ub(bp, 5)
    bp += 2 * nt
    return (bp + 7) // 8 - offset


def patch_perks_tile_item_center(tags) -> tuple[int, int]:
    """Center the page-number textField inside PerksLoadoutTileItem (24x24 box).

    Originally cid=23/30/32/33 had rect (-2, 20, -2, 20.2) placed at (tx=4, ty=4),
    putting its horizontal center at 13.0 instead of 12.0 (+1.0 px right) and vertical
    center at 13.1 instead of 12.0 (+1.1 px down). Widening the rect to (-2, 26, -2, 20.2)
    (inner box [0, 24]) and placing it at (tx=0, ty=3) centers both 1-digit and 2-digit
    page numbers cleanly at (12.0, 12.1) across all 4 button states.
    """
    target_cids = {23, 30, 32, 33}
    new_rect_vals = (-40, 520, -40, 404)  # twips: (-2.0, 26.0, -2.0, 20.2) px
    r_nb = _swf_signed_nbits(new_rect_vals)
    new_rect = _swf_pack_bits([(r_nb, 5)] + [(v, r_nb) for v in new_rect_vals])

    new_tx, new_ty = 0, 60  # twips: (0.0, 3.0) px
    t_nb = _swf_signed_nbits((new_tx, new_ty))
    new_mat = _swf_pack_bits([(0, 1), (0, 1), (t_nb, 5), (new_tx, t_nb), (new_ty, t_nb)])

    edit_patched = 0
    place_patched = 0
    for ti, (tt, td, _) in enumerate(tags):
        if tt == 37:
            (cid,) = struct.unpack_from("<H", td, 0)
            if cid in target_cids:
                old_rlen = _swf_rect_byte_len(td, 2)
                tags[ti][1] = td[:2] + new_rect + td[2 + old_rlen:]
                tags[ti][2] = True
                edit_patched += 1
        elif tt == 39:
            (cid, frames) = struct.unpack_from("<HH", td, 0)
            if cid == 34:
                out = bytearray(td[:4])
                p = 4
                while p < len(td):
                    (h,) = struct.unpack_from("<H", td, p)
                    c, ln, hdr = h >> 6, h & 0x3F, 2
                    if ln == 0x3F:
                        (ln,) = struct.unpack_from("<I", td, p + 2)
                        hdr = 6
                    sub = td[p + hdr : p + hdr + ln]
                    if c == 26 and len(sub) >= 6:
                        f1 = sub[0]
                        if (f1 & 0x02) and (f1 & 0x04):
                            (ch,) = struct.unpack_from("<H", sub, 3)
                            if ch in target_cids and b"textField\x00" in sub:
                                old_mlen = _swf_matrix_byte_len(sub, 5)
                                sub = sub[:5] + new_mat + sub[5 + old_mlen:]
                                place_patched += 1
                    if len(sub) >= 0x3F:
                        out += struct.pack("<HI", (c << 6) | 0x3F, len(sub)) + sub
                    else:
                        out += struct.pack("<H", (c << 6) | len(sub)) + sub
                    p += hdr + ln
                    if c == 0:
                        break
                tags[ti][1] = bytes(out)
                tags[ti][2] = True
    assert edit_patched == 4 and place_patched == 4, (
        f"PerksLoadoutTileItem patch mismatch: edit={edit_patched}, place={place_patched}"
    )
    return edit_patched, place_patched


def main():
    if os.path.exists(OUT_SNAP) and not os.path.exists(BAK_SNAP):
        shutil.copy2(OUT_SNAP, BAK_SNAP)
        print(f"Backed up {OUT_SNAP} -> {BAK_SNAP}")

    # (base_snap, entry_name, tag_specs, mode)
    #   mode == "runtime":  inject ParasiteTimerTip (2005) + HudInfoPing (2006; bundles PingChatFmt)
    #   mode == "chatlib":  inject PingChatFmt DoABC2 library (for GameChatWindow.OnTeamMessage)
    #   mode == "itemshop": inject ShopInfoPing (2001) on top of zz_ItemShop.snap (preserves ShopRefund 2000!)
    all_lobbies = ("CustomGameLobbyChatWindow", "PostGameLobbyChatWindow", "ShaperSelectChatWindow")
    sources = [
        ("zz_CollectionItems.snap", "UI/Scaleform/CDN/swf/code/UIRuntime.gfx", [
            (394, False, False, (), (), True, False, False, False),
            (468, True, False, (), (), False, False, False, False),
            (469, False, False, ("CustomGameLobbyChatWindow",), (), False, False, False, False),
            (470, False, False, (), (), False, False, False, True),
            (562, False, False, (), (), False, False, True, False),
            (564, False, True, (), (), False, False, False, False),
            (567, False, False, (), ("PvPLobbyChatWindow",), False, False, False, False),
            (568, False, False, ("PostGameLobbyChatWindow",), (), False, False, False, False),
            (573, False, False, ("ShaperSelectChatWindow",), (), False, False, False, False),
        ], "runtime"),
        ("Scaleform.snap",          "UI/Scaleform/UIContainer.gfx", [
            (64,  False, False, (), (), False, False, False, True),
            (264, True, False, (), (), False, False, False, False),
            (265, False, True, (), (), False, False, False, False),
            (269, False, False, (), ("PvPLobbyChatWindow",), False, False, False, False),
            (271, False, False, ("CustomGameLobbyChatWindow",), (), False, False, False, False),
            (272, False, False, ("PostGameLobbyChatWindow",), (), False, False, False, False),
            (278, False, False, ("ShaperSelectChatWindow",), (), False, False, False, False),
            (411, False, False, (), (), False, False, True, False),
        ], "chatlib"),
        ("zz_Chat.snap",            "UI/Scaleform/Global/Chat.gfx", [
            (492, True, True, all_lobbies, ("PvPLobbyChatWindow",), False, False, True, True),
        ], "chat"),
        ("zz_PVPLobby.snap",        "UI/Scaleform/Battlegrounds/PVPLobbyUI.gfx", [
            (210, False, False, (), (), False, True, True, False),
        ], "none"),
        ("Battlegrounds.snap",      "UI/Scaleform/Battlegrounds/Perks.gfx",    [],                                       "perks"),
        ("Battlegrounds.snap",      "UI/Scaleform/Battlegrounds/ShaperSelect.gfx", [],                                   "shaperselect"),
        ("zz_ItemShop.snap",        "UI/Scaleform/HUD/ItemShopUI.gfx",         [],                                       "itemshop"),
        ("HUD.snap",                "UI/Scaleform/HUD/AbilityPanel.gfx",       [],                                       "tooltip"),
        ("HUD.snap",                "UI/Scaleform/HUD/Scoreboard.gfx",         [],                                       "tooltip"),
        ("HUD.snap",                "UI/Scaleform/HUD/TargetPanel.gfx",        [],                                       "tooltip"),
        ("HUD.snap",                "UI/Scaleform/HUD/DeathRecap.gfx",         [],                                       "tooltip"),
        ("zz_AfterActionReview.snap", "UI/Scaleform/Battlegrounds/AfterActionReviewUI.gfx", [],                          "tooltip"),
        ("zz_ServerPicker.snap",    "UI/Scaleform/LoginScreen/LoginScreen_BG.gfx", [],                                   "login"),
    ]

    packed_entries = []
    for base_snap, entry_name, tag_specs, mode in sources:
        raw = snap_read(os.path.join(DATA_DIR, base_snap), entry_name)
        ver, swf_header, tags = parse_swf(raw)
        print(f"\nPatching {entry_name} from {base_snap} (v{ver}, {len(tags)} tags)...")
        for tag_idx, do_base, do_game, lobby_classes, mute_sync_classes, do_custom_inv, do_pvp_inv, do_helpers_inv, do_prac_chat in tag_specs:
            tt, td, is_long = tags[tag_idx]
            assert tt == 82, f"tag[{tag_idx}] is type {tt}, expected 82 (DoABC2)"
            tags[tag_idx][1] = patch_doabc2_tag(
                td, do_base, do_game, f"{os.path.basename(entry_name)}[{tag_idx}]",
                lobby_classes, mute_sync_classes,
                do_custom_invite=do_custom_inv, do_pvp_invite=do_pvp_inv, do_helpers_invite=do_helpers_inv,
                do_practice_chat=do_prac_chat,
            )
            tags[tag_idx][2] = True

        if mode in ("runtime", "chatlib", "chat", "itemshop", "tooltip"):
            tt_hits = 0
            for ti, (tt, td, _) in enumerate(tags):
                if tt == 82 and b"BuildTooltipForInventoryItem" in td:
                    z = td.index(0, 4)
                    abc = ABCFile(td[z + 1:])
                    n_hit = patch_tooltip_cost_left(abc, f"{os.path.basename(entry_name)}[{ti}]")
                    if n_hit > 0:
                        tags[ti][1] = td[:z + 1] + abc.to_bytes()
                        tags[ti][2] = True
                        tt_hits += n_hit
            assert tt_hits == 2, f"{entry_name}: expected 2 item tooltip Cost/Sell swaps, got {tt_hits}"
            print(f"  [{os.path.basename(entry_name)}] ToolTipHelpers Cost/Sells-for moved top-right -> top-left ({tt_hits} builders)")

        show_idx = next(i for i, (tt, _, _) in enumerate(tags) if tt == 1)
        if mode == "runtime":
            assert_char_id_free(tags, 2005, entry_name)
            assert_char_id_free(tags, 2006, entry_name)
            pt_tags, pt_len = build_parasite_timer_tags(char_id=2005, depth=2005)
            hp_tags, hp_len = build_sprite_class_tags(
                os.path.join(HUDPING_DIR, "HudInfoPing.abc"), "HudInfoPing", "hudinfoping", char_id=2006, depth=2006
            )
            tags[show_idx:show_idx] = pt_tags + hp_tags
            print(f"  [UIRuntime.gfx] Injected ParasiteTimerTip (2005, {pt_len} B) + HudInfoPing (2006, {hp_len} B) at tag[{show_idx}]")
        elif mode == "chatlib":
            pf_tag, pf_len = build_library_doabc_tag(os.path.join(HUDPING_DIR, "PingChatFmt.abc"), "pingchatfmt")
            tags.insert(show_idx, pf_tag)
            print(f"  [{os.path.basename(entry_name)}] Injected PingChatFmt DoABC2 library ({pf_len} B) at tag[{show_idx}]")
        elif mode == "chat":
            assert_char_id_free(tags, 2007, entry_name)
            pf_tag, pf_len = build_library_doabc_tag(os.path.join(HUDPING_DIR, "PingChatFmt.abc"), "pingchatfmt")
            lc_tags, lc_len = build_sprite_class_tags(
                os.path.join(HUDPING_DIR, "LobbyChatCopy.abc"), "LobbyChatCopy", "lobbychatcopy", char_id=2007, depth=2007
            )
            tags[show_idx:show_idx] = [pf_tag] + lc_tags
            print(f"  [{os.path.basename(entry_name)}] Injected PingChatFmt ({pf_len} B) + LobbyChatCopy (2007, {lc_len} B) at tag[{show_idx}]")
        elif mode == "perks":
            assert_char_id_free(tags, 2002, entry_name)
            ls_tags, ls_len = build_sprite_class_tags(
                os.path.join(HUDPING_DIR, "LoadoutShare.abc"), "LoadoutShare", "loadoutshare", char_id=2002, depth=2002
            )
            tags[show_idx:show_idx] = ls_tags
            ep, pp = patch_perks_tile_item_center(tags)
            print(f"  [Perks.gfx] Injected LoadoutShare (2002, {ls_len} B) at tag[{show_idx}] + centered PerksLoadoutTileItem textField ({ep} rects, {pp} placements)")
        elif mode == "shaperselect":
            assert_char_id_free(tags, 2004, entry_name)
            ss_tags, ss_len = build_sprite_class_tags(
                os.path.join(HUDPING_DIR, "ShaperSelectLoadout.abc"), "ShaperSelectLoadout", "shaperselectloadout", char_id=2004, depth=2004
            )
            tags[show_idx:show_idx] = ss_tags
            print(f"  [ShaperSelect.gfx] Injected ShaperSelectLoadout (2004, {ss_len} B) at tag[{show_idx}]")
        elif mode == "itemshop":
            top_aligned = False
            refund_patched = 0
            for ti, (tt, td, _) in enumerate(tags):
                if tt == 82:
                    z = td.index(0, 4)
                    if b"ItemShopUI" in td:
                        abc = ABCFile(td[z + 1:])
                        if patch_itemshop_top_align(abc):
                            assert patch_itemshop_path_events(abc), "ItemShopUI.UpdatePathDisplay path event hook failed"
                            tags[ti][1] = td[:z + 1] + abc.to_bytes()
                            tags[ti][2] = True
                            top_aligned = True
                            print(f"  [ItemShopUI.gfx[{ti}]] ItemShopUI.UpdatePathDisplay pinned tier lists to mListY0 + hooked dgPathBefore/dgPathAfter")
                    elif b"ShopRefund" in td:
                        abc = ABCFile(td[z + 1:])
                        n_ref = patch_shoprefund_leftlines(abc)
                        if n_ref > 0:
                            tags[ti][1] = td[:z + 1] + abc.to_bytes()
                            tags[ti][2] = True
                            refund_patched += n_ref
                            print(f"  [ItemShopUI.gfx[{ti}]] ShopRefund tooltip guard updated rightLines -> leftLines ({n_ref})")
            assert top_aligned, "ItemShopUI.UpdatePathDisplay not found in ItemShopUI.gfx"
            assert refund_patched == 1, f"ShopRefund rightLines string: expected 1, got {refund_patched}"
            assert_char_id_free(tags, 2001, entry_name)
            sp_tags, sp_len = build_sprite_class_tags(
                os.path.join(HUDPING_DIR, "ShopInfoPing.abc"), "ShopInfoPing", "shopinfoping", char_id=2001, depth=2001
            )
            tags[show_idx:show_idx] = sp_tags
            print(f"  [ItemShopUI.gfx] Injected ShopInfoPing (2001, {sp_len} B; preserved ShopRefund 2000) at tag[{show_idx}]")
        elif mode == "login":
            assert_char_id_free(tags, 2003, entry_name)
            rp_tags, rp_len = build_sprite_class_tags(
                os.path.join(HUDPING_DIR, "RememberPassword.abc"), "RememberPassword", "rememberpassword", char_id=2003, depth=2003
            )
            tags[show_idx:show_idx] = rp_tags
            print(f"  [LoginScreen_BG.gfx] Injected RememberPassword (2003, {rp_len} B; preserved ServerPicker) at tag[{show_idx}]")

        new_gfx = rebuild_swf(ver, swf_header, tags)
        print(f"  Rebuilt {entry_name}: {len(raw)} -> {len(new_gfx)} B (sha256={hashlib.sha256(new_gfx).hexdigest()[:16]})")
        packed_entries.append((entry_name, new_gfx))

    # Pack static Spiritstone & Spark catalog for ShaperSelectLoadout (Channel/dgperks.json)
    perks_catalog_path = os.path.join(HUDPING_DIR, "dgperks.json")
    assert os.path.exists(perks_catalog_path), f"Missing {perks_catalog_path}"
    perks_catalog_bytes = open(perks_catalog_path, "rb").read()
    packed_entries.append(("UI/Scaleform/Channel/dgperks.json", perks_catalog_bytes))
    print(f"\nPacked UI/Scaleform/Channel/dgperks.json: {len(perks_catalog_bytes)} B (sha256={hashlib.sha256(perks_catalog_bytes).hexdigest()[:16]})")

    # Pack up-to-date Collection Items list (Collection/dgitems.json) from content_rezen.json
    # Overrides zz_CollectionItems.snap so Collection -> Items reflects all Reborn Vim costs, stats, and passives.
    content_rezen_path = os.path.join(BASE, r"Dawngate Offline\Dawngate-Data\data\content_rezen.json")
    assert os.path.exists(content_rezen_path), f"Missing {content_rezen_path}"
    coll_items_bytes = patch_login_movie.item_list(content_rezen_path)
    packed_entries.append((patch_login_movie.ITEMS_PATH, coll_items_bytes))
    print(f"Packed {patch_login_movie.ITEMS_PATH}: {len(coll_items_bytes)} B (sha256={hashlib.sha256(coll_items_bytes).hexdigest()[:16]})")

    # Pack aligned Options UI SWFs (overrides zz_Options.snap so Start-Server.exe startup never reverts them)
    import patch_options_layout
    print("\nPatching Options UI layout (all sections aligned to bottom y=425.2)...")
    opt_entries = patch_options_layout.build_aligned_options_entries(
        os.path.join(DATA_DIR, "Options.snap"),
        os.path.join(DATA_DIR, "zz_Options.snap"),
    )
    packed_entries.extend(opt_entries)

    # Sort entries case-insensitively (matching stock .snap archives) and pack into zz_zzChatLevel.snap
    packed_entries.sort(key=lambda x: x[0].lower())
    snap_bytes = snap.pack_bytes(packed_entries)
    with open(OUT_SNAP, "wb") as f:
        f.write(snap_bytes)
    print(f"\nWROTE {OUT_SNAP}: {len(snap_bytes)} B sha256={hashlib.sha256(snap_bytes).hexdigest()[:16]}")


if __name__ == "__main__":
    main()
