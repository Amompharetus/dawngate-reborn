// Dawngate Reborn — League-style HUD/Scoreboard Information Ping chat renderer & team-only cooldown sync bus.
//
// Injected as a DoABC2 library class into UIRuntime.gfx, UIContainer.gfx, and Chat.gfx, and called from the
// entry guard of GameChatWindow.OnTeamMessage(channelId, persona, message).
//
// Wire protocols over Blaze TG-<game>-<team> (strictly team-only + spectators; enemies never receive packets):
//   1) ~DP|<kind>|<ts>|<a1>|<a2>|<a3>   Information ping -> League-colored HTML in GameChatWindow + generic ping SFX
//   2) ~DS|<shaper>|<r>|<s0>|<s1>|<s2>  Silent ally cooldown state sync -> updates shared __dgPingBus.allyCD
//   3) ~DQ                              Silent sync request on match join/reconnect -> nudges teammates to send ~DS
package {
    import flash.display.DisplayObject;
    import flash.display.DisplayObjectContainer;
    import flash.display.MovieClip;
    import flash.display.Sprite;
    import flash.display.Stage;
    import flash.events.MouseEvent;
    import flash.external.ExternalInterface;
    import flash.geom.Rectangle;
    import flash.text.TextField;
    import flash.utils.getDefinitionByName;
    import flash.utils.getQualifiedClassName;
    import flash.utils.getTimer;

    public class PingChatFmt extends Sprite {
        public static const PREFIX_PING:String = "~DP|";
        public static const PREFIX_SYNC:String = "~DS|";
        public static const PREFIX_QUERY:String = "~DQ";
        public static const PREFIX_LIGHTNING:String = "~DGLM|";

        private static const BUS_NAME:String = "__dgPingBus";
        private static const PING_SOUND:String = "Play_In_Game_ping_generic";
        private static const COUNTDOWN_TICK_SOUND:String = "Play_UI_Countdown_tick";

        // League-familiar color palette harmonised with Dawngate team chat
        private static const COL_TIME:String  = "#FFFFFF"; // white match time MM:SS (no brackets)
        private static const COL_ALLY:String  = "#59EBFE"; // Dawngate team cyan / ally blue
        private static const COL_ENEMY:String = "#FF5555"; // League enemy red
        private static const COL_ITEM:String  = "#F0C44C"; // League gold (abilities, spells, items, buffs, objectives)
        private static const COL_READY:String = "#4CE666"; // crisp green (Ready, Alive, Can purchase, low ping)
        private static const COL_CD:String    = "#FFFFFF"; // crisp white (cooldowns, not learned, not enough resource, timers)
        private static const COL_MED:String   = "#FFE04D"; // crisp yellow (medium health / ping)
        private static const COL_DEAD:String  = "#FF6B6B"; // soft coral-red (Respawning in Xs, critical HP, high ping)
        private static const COL_VIM:String   = "#FFD44D"; // Dawngate Vim gold
        private static const COL_TEXT:String  = "#EFEFEF"; // clean off-white connectors & labels
        private static const COL_RES:String   = "#66D9FF"; // resource bar cyan-blue
        private static const COL_WARN:String  = "#FFD44D"; // spam throttle notice

        private static var fallbackBus:Object = null;

        /** Shared dynamic MovieClip on stage so Chat.gfx and UIRuntime.gfx share allyCD & matchTime across AppDomains. */
        public static function getBus(refObj:Object):Object {
            try {
                var stg:DisplayObjectContainer = null;
                if (refObj is DisplayObject && DisplayObject(refObj).stage != null) {
                    stg = DisplayObject(refObj).stage;
                }
                if (stg != null) {
                    var existing:DisplayObject = stg.getChildByName(BUS_NAME);
                    if (existing != null) {
                        return existing;
                    }
                    var mc:MovieClip = new MovieClip();
                    mc.name = BUS_NAME;
                    mc.visible = false;
                    mc.mouseEnabled = false;
                    mc.mouseChildren = false;
                    mc["allyCD"] = {};
                    mc["syncReqAt"] = 0;
                    mc["matchTime"] = "";
                    mc["chatWin"] = null;
                    mc["pauseText"] = "";
                    mc["pauseExpireAt"] = 0;
                    mc["pauseVer"] = 0;
                    mc["lightningMode"] = false;
                    mc["chatWins"] = [];
                    mc["chatWheelBound"] = false;
                    stg.addChild(mc);
                    return mc;
                }
            } catch (err:Error) {
            }
            if (fallbackBus == null) {
                fallbackBus = {allyCD: {}, syncReqAt: 0, matchTime: "", chatWin: null, pauseText: "", pauseExpireAt: 0, pauseVer: 0, lightningMode: false, chatWins: [], chatWheelBound: false};
            }
            return fallbackBus;
        }

        private static function isGameChatWin(win:Object):Boolean {
            if (win == null) return false;
            try {
                var qn:String = getQualifiedClassName(win);
                if (qn == "Chat_GameChatWindow" || qn == "maxis.chat.windows::GameChatWindow") {
                    return true;
                }
                if (qn != null && qn.length >= 16 && qn.substr(qn.length - 16) == "::GameChatWindow") {
                    return true;
                }
            } catch (err:Error) {
            }
            return false;
        }

        private static function isWinOnScreen(w:DisplayObject):Boolean {
            if (w == null || w.stage == null) return false;
            var cur:DisplayObject = w;
            while (cur != null) {
                if (!cur.visible || cur.alpha <= 0.01) return false;
                cur = cur.parent;
            }
            return true;
        }

        private static function isTargetInGroupPanel(w:Object, target:DisplayObject):Boolean {
            if (w == null || target == null) return false;
            try {
                var gp:DisplayObject = w["m_groupPanel"] as DisplayObject;
                if (gp != null && gp.visible) {
                    if (target === gp) return true;
                    if (gp is DisplayObjectContainer && DisplayObjectContainer(gp).contains(target)) return true;
                }
            } catch (err:Error) {
            }
            return false;
        }

        private static function scrollChatWin(win:Object, delta:Number):Boolean {
            if (win == null || isNaN(delta) || delta == 0 || isGameChatWin(win)) {
                return false;
            }
            var tf:TextField = null;
            var sb:Object = null;
            try {
                tf = win["m_chatText"] as TextField;
                sb = win["m_scrollBar"];
            } catch (err:Error) {
                return false;
            }
            if (tf == null) return false;
            var maxV:int = int(tf.maxScrollV);
            if (maxV <= 1) return false;

            var curV:int = int(tf.scrollV);
            if (curV < 1) curV = 1;
            if (curV > maxV) curV = maxV;

            var dir:int = (delta > 0) ? -1 : 1;
            var mag:int = int(Math.round(Math.abs(delta)));
            if (mag < 1) mag = 1;
            if (mag > 6) mag = 6;
            var step:int = mag * 2; // 2 lines per notch (matches BaseChatWindow.SCROLL_SPEED = 2)

            var nextV:int = curV + dir * step;
            if (nextV < 1) nextV = 1;
            if (nextV > maxV) nextV = maxV;

            tf.scrollV = nextV;
            if (sb != null) {
                try {
                    sb["position"] = (nextV <= 1) ? 0 : nextV;
                    tf.scrollV = nextV;
                } catch (err2:Error) {
                }
            }
            return true;
        }

        /**
         * Register a frontend BaseChatWindow (Custom/Practice/Versus/ShaperSelect/PostGame/ChatWindow)
         * on the shared stage MOUSE_WHEEL capture listener so scrolling works anywhere over the chat box.
         */
        public static function registerChatWin(win:Object):void {
            if (win == null || !(win is DisplayObject) || isGameChatWin(win)) {
                return;
            }
            var stg:Stage = DisplayObject(win).stage;
            if (stg == null) {
                return;
            }
            var bus:Object = getBus(win);
            var wins:Array = bus["chatWins"] as Array;
            if (wins == null) {
                wins = [];
                bus["chatWins"] = wins;
            }
            if (wins.indexOf(win) < 0) {
                if (wins.length > 32) {
                    var kept:Array = [];
                    for (var i:int = 0; i < wins.length; i++) {
                        var dw:DisplayObject = wins[i] as DisplayObject;
                        if (dw != null && dw.stage != null) {
                            kept.push(dw);
                        }
                    }
                    wins = kept;
                    bus["chatWins"] = wins;
                }
                wins.push(win);
            }
            if (!bus["chatWheelBound"]) {
                bus["chatWheelBound"] = true;
                stg.addEventListener(MouseEvent.MOUSE_WHEEL, onStageChatWheel, true, 100, false);
                stg.addEventListener(MouseEvent.MOUSE_WHEEL, onStageChatWheel, false, 100, false);
            }
        }

        /** Replacement body for BaseChatWindow._OnMouseScroll (GameChatWindow overrides _OnMouseScroll). */
        public static function onChatWheel(win:Object, e:Object):void {
            if (win == null || e == null || isGameChatWin(win)) {
                return;
            }
            var d:Number = Number(e["delta"]);
            if (isNaN(d) || d == 0) return;
            if (scrollChatWin(win, d)) {
                try {
                    e.stopImmediatePropagation();
                    e.preventDefault();
                } catch (err:Error) {
                }
            }
        }

        private static function isTargetBehindWin(w:DisplayObject, target:DisplayObject, stg:Stage):Boolean {
            if (target == null || target === stg) return true;
            if (target is DisplayObjectContainer && DisplayObjectContainer(target).contains(w)) return true;
            var p:DisplayObjectContainer = w.parent;
            if (p != null && p.contains(target)) {
                var c:DisplayObject = target;
                while (c != null && c.parent !== p) {
                    c = c.parent;
                }
                if (c != null && c.parent === p) {
                    try {
                        return p.getChildIndex(c) < p.getChildIndex(w);
                    } catch (err:Error) {
                    }
                }
            }
            return false;
        }

        private static function onStageChatWheel(e:MouseEvent):void {
            if (e == null || e.delta == 0) return;
            var stg:Stage = e.currentTarget as Stage;
            if (stg == null) return;
            // Execute once per event: capture phase (1) for descendants, or AT_TARGET (2) when target === stage
            if (e.eventPhase == 3) return;

            var bus:Object = getBus(stg);
            var wins:Array = bus["chatWins"] as Array;
            if (wins == null || wins.length == 0) return;

            var target:DisplayObject = e.target as DisplayObject;
            var bestWin:DisplayObject = null;
            var i:int;
            var w:DisplayObject;

            // Pass 1: direct hit on the chat window or any of its children (except room member list m_groupPanel)
            for (i = wins.length - 1; i >= 0; i--) {
                w = wins[i] as DisplayObject;
                if (!isWinOnScreen(w)) continue;
                if (target != null && (target === w || (w is DisplayObjectContainer && DisplayObjectContainer(w).contains(target)))) {
                    if (isTargetInGroupPanel(w, target)) {
                        return;
                    }
                    bestWin = w;
                    break;
                }
            }

            // Pass 2: stage-bounds fallback when target fell through to stage, an ancestor, or a sibling behind w
            if (bestWin == null) {
                var sx:Number = e.stageX;
                var sy:Number = e.stageY;
                for (i = wins.length - 1; i >= 0; i--) {
                    w = wins[i] as DisplayObject;
                    if (!isWinOnScreen(w)) continue;
                    if (!isTargetBehindWin(w, target, stg)) {
                        continue;
                    }
                    var hitRect:Rectangle = null;
                    try {
                        var tfObj:DisplayObject = w["m_chatText"] as DisplayObject;
                        if (tfObj != null && tfObj.visible) {
                            hitRect = tfObj.getBounds(stg);
                        }
                        var sbObj:DisplayObject = w["m_scrollBar"] as DisplayObject;
                        if (sbObj != null && sbObj.visible) {
                            var sbr:Rectangle = sbObj.getBounds(stg);
                            if (sbr != null && sbr.width > 0 && sbr.height > 0) {
                                hitRect = (hitRect != null) ? hitRect.union(sbr) : sbr;
                            }
                        }
                    } catch (errR:Error) {
                    }
                    if (hitRect == null || hitRect.width <= 0 || hitRect.height <= 0) {
                        hitRect = w.getBounds(stg);
                    }
                    if (hitRect != null && sx >= hitRect.x - 10 && sx <= hitRect.x + hitRect.width + 10 &&
                        sy >= hitRect.y - 10 && sy <= hitRect.y + hitRect.height + 10) {
                        bestWin = w;
                        break;
                    }
                }
            }

            if (bestWin != null && scrollChatWin(bestWin, e.delta)) {
                e.stopImmediatePropagation();
                e.preventDefault();
            }
        }

        /**
         * Entry point called from GameChatWindow.OnTeamMessage(channelId, persona, msg).
         * Returns:
         *   0 = normal team chat message (fall through to stock OnTeamMessage)
         *   1 = silent sync message (~DS / ~DQ; return immediately, no fade reset)
         *   2 = formatted info ping (~DP; OnTeamMessage calls private _ResetFade if unfocused and returns)
         */
        public static function handle(win:Object, persona:Object, msg:String):int {
            if (msg == null || msg.length < 3 || msg.charCodeAt(0) != 126) { // '~'
                return 0;
            }
            // Remember active GameChatWindow reference on bus for local-only spam notices
            var bus:Object = getBus(win);
            if (win != null) {
                bus["chatWin"] = win;
            }

            if (msg.indexOf(PREFIX_LIGHTNING) == 0) {
                bus["lightningMode"] = (msg == PREFIX_LIGHTNING + "1");
                return 1;
            }
            if (msg == PREFIX_QUERY || msg.indexOf(PREFIX_QUERY + "|") == 0) {
                bus["syncReqAt"] = getTimer();
                return 1;
            }
            if (msg.indexOf(PREFIX_SYNC) == 0) {
                handleSync(bus, persona, msg);
                return 1;
            }
            if (msg.indexOf(PREFIX_PING) == 0) {
                handlePing(win, bus, persona, msg);
                return 2;
            }
            return 0;
        }

        /**
         * Entry point called right before TextFieldEx.appendHtml(m_chatText, html) in BaseChatWindow.AppendMessage.
         * Prepends white unbracketed match time ("11:09 ") to EVERY in-game chat line (normal pings like
         * Missing/Danger/OnMyWay/Assist, team/all chat, whispers, system messages, etc.) while leaving
         * lobby/frontend chat windows completely untouched.
         */
        public static function prependTime(win:Object, html:String):String {
            if (html == null || html == "" || win == null) {
                return html;
            }
            try {
                var out:String = html;
                // Capitalize [all] / [team] / [lobby] channel display tags in both lobby and in-game chat
                // without touching internal channel keys (so SwitchToChannel never breaks).
                if (out.indexOf("[all]") >= 0) {
                    out = out.split("[all]").join("[All]");
                }
                if (out.indexOf("[team]") >= 0) {
                    out = out.split("[team]").join("[Team]");
                }
                if (out.indexOf("[lobby]") >= 0) {
                    out = out.split("[lobby]").join("[Lobby]");
                }
                if (!win.hasOwnProperty("showWithoutFocus")) {
                    return out;
                }
                var bus:Object = getBus(win);
                if (bus == null) {
                    return out;
                }
                bus["chatWin"] = win;
                var ts:String = (bus["matchTime"] != null) ? String(bus["matchTime"]) : "";
                if (ts == "") {
                    return out;
                }
                var tag:String = fc(COL_TIME, esc(ts)) + " ";
                if (out.indexOf(tag) == 0) {
                    return out;
                }
                return tag + out;
            } catch (e:Error) {
            }
            return html;
        }

        /**
         * Entry point called from GameChatWindow.OnGameSystemMessage(contents, type)
         * to drive the center-screen pause / resume countdown banner without altering system chat output.
         */
        public static function onSysMsg(win:Object, raw:String):void {
            if (raw == null || raw == "") {
                return;
            }
            try {
                var s:String = raw.replace(/<[^>]*>/g, "").replace(/^\s+|\s+$/g, "");
                if (s == "") {
                    return;
                }
                var bus:Object = getBus(win);
                if (win != null) {
                    bus["chatWin"] = win;
                }
                if (s.indexOf("Game resumed.") >= 0) {
                    bus["pauseText"] = "";
                    bus["pauseExpireAt"] = 0;
                    bus["pauseVer"] = int(bus["pauseVer"]) + 1;
                    return;
                }
                var low:String = s.toLowerCase();
                if (low.indexOf("lightning items only") >= 0) {
                    bus["lightningMode"] = true;
                }
                var rIdx:int = low.indexOf("resuming the game in ");
                if (rIdx >= 0) {
                    var rest:String = s.substring(rIdx + 21);
                    var digits:String = "";
                    for (var i:int = 0; i < rest.length; i++) {
                        var ch:int = rest.charCodeAt(i);
                        if (ch >= 48 && ch <= 57) {
                            digits += rest.charAt(i);
                        } else if (digits.length > 0) {
                            break;
                        }
                    }
                    if (digits.length > 0) {
                        var sec:int = parseInt(digits, 10);
                        if (!isNaN(sec) && sec > 0) {
                            var nowMs:int = getTimer();
                            bus["pauseText"] = "The game is resuming in " + String(sec) + "...";
                            bus["pauseExpireAt"] = nowMs + 8000;
                            bus["pauseVer"] = int(bus["pauseVer"]) + 1;
                            if (sec <= 5 && (nowMs - int(bus["pauseTickAt"])) > 400) {
                                bus["pauseTickAt"] = nowMs;
                                try {
                                    ExternalInterface.call("Global.PlaySound", "countdown", COUNTDOWN_TICK_SOUND);
                                } catch (cse:Error) {
                                }
                            }
                            return;
                        }
                    }
                }
                if (s.indexOf(" paused the game.") >= 0) {
                    bus["pauseText"] = "The game is paused";
                    bus["pauseExpireAt"] = 0;
                    bus["pauseVer"] = int(bus["pauseVer"]) + 1;
                }
            } catch (e:Error) {
            }
        }

        private static function handleSync(bus:Object, persona:Object, msg:String):void {
            // ~DS|<shaper>|<rState>|<s0Cd>|<s1Cd>|<s2Cd>
            var parts:Array = msg.split("|");
            if (parts.length < 6) {
                return;
            }
            var playerName:String = "";
            var shaperName:String = String(parts[1]);
            try {
                if (persona != null) {
                    if (persona.m_persona != null) {
                        playerName = String(persona.m_persona);
                    }
                    if (shaperName == "" && persona.m_id != null) {
                        var sn:* = ExternalInterface.call("MaxisChat.GetShaperNameForPlayerId", persona.m_id);
                        if (sn != null && String(sn) != "") {
                            shaperName = String(sn);
                        }
                    }
                }
            } catch (e:Error) {
            }
            var entry:Object = {
                player: playerName,
                shaper: shaperName,
                r: parseInt(parts[2], 10),
                s0: parseInt(parts[3], 10),
                s1: parseInt(parts[4], 10),
                s2: parseInt(parts[5], 10),
                atMs: getTimer()
            };
            if (isNaN(entry.r)) entry.r = -2;
            if (isNaN(entry.s0)) entry.s0 = -2;
            if (isNaN(entry.s1)) entry.s1 = -2;
            if (isNaN(entry.s2)) entry.s2 = -2;

            var map:Object = bus["allyCD"];
            if (map == null) {
                map = {};
                bus["allyCD"] = map;
            }
            if (playerName != "") {
                map["p:" + playerName.toLowerCase()] = entry;
            }
            if (shaperName != "") {
                map["s:" + shaperName.toLowerCase()] = entry;
            }
        }

        private static function handlePing(win:Object, bus:Object, persona:Object, msg:String):void {
            // ~DP|<kind>|<ts>|<a1>|<a2>|<a3>
            var parts:Array = msg.split("|");
            if (parts.length < 4) {
                return;
            }
            var kind:String = String(parts[1]);
            var ts:String = String(parts[2]);
            var a1:String = parts.length > 3 ? String(parts[3]) : "";
            var a2:String = parts.length > 4 ? String(parts[4]) : "";
            var a3:String = parts.length > 5 ? String(parts[5]) : "";

            if (ts == "" && bus != null && bus["matchTime"] != null) {
                ts = String(bus["matchTime"]);
            }

            // Build sender prefix: "[08:42] PlayerName (ShaperName): "
            var pName:String = "";
            var pShaper:String = "";
            try {
                if (persona != null) {
                    if (persona.m_persona != null) {
                        pName = String(persona.m_persona);
                    }
                    if (persona.m_id != null) {
                        var sn:* = ExternalInterface.call("MaxisChat.GetShaperNameForPlayerId", persona.m_id);
                        if (sn != null && String(sn) != "") {
                            pShaper = String(sn);
                        }
                    }
                }
            } catch (e:Error) {
            }

            var prefix:String = "";
            if (ts != "") {
                prefix += fc(COL_TIME, esc(ts)) + " ";
            }
            var senderLabel:String = pName != "" ? pName : "Teammate";
            if (pShaper != "") {
                senderLabel += " (" + pShaper + ")";
            }
            prefix += fc(COL_ALLY, esc(senderLabel)) + fc(COL_TEXT, ":") + " ";

            var body:String = formatBody(kind, a1, a2, a3);
            if (body == "") {
                return;
            }

            appendHtmlLine(win, prefix + body, true);

            try {
                ExternalInterface.call("Global.PlaySound", "ping", PING_SOUND);
            } catch (se:Error) {
            }
        }

        /** Append a local-only yellow notice (e.g. spam throttle) directly into GameChatWindow. */
        public static function showLocalNotice(win:Object, text:String):void {
            if (win == null || text == "") {
                return;
            }
            var bus:Object = getBus(win);
            var ts:String = (bus != null && bus["matchTime"] != null) ? String(bus["matchTime"]) : "";
            var pre:String = (ts != "") ? (fc(COL_TIME, esc(ts)) + " ") : "";
            appendHtmlLine(win, pre + fc(COL_WARN, esc(text)), true);
            try {
                if (win.m_textInput != null && !win.m_textInput.focused && win.hasOwnProperty("showWithoutFocus")) {
                    win["showWithoutFocus"]();
                }
            } catch (e:Error) {
            }
        }

        private static function appendHtmlLine(win:Object, html:String, updateScroll:Boolean):void {
            if (win == null) {
                return;
            }
            try {
                var tf:Object = win.m_chatText;
                if (tf == null) {
                    return;
                }
                var atBottom:Boolean = (tf.scrollV == tf.maxScrollV);
                var tfe:Object = getDefinitionByName("scaleform.gfx.TextFieldEx");
                tfe["appendHtml"](tf, html + "\n");
                if (updateScroll && atBottom) {
                    tf.scrollV = tf.maxScrollV;
                }
                if (win.m_scrollBar != null) {
                    try {
                        var pageSz:int = Math.max(1, int(tf.bottomScrollV) - int(tf.scrollV) + 1);
                        win.m_scrollBar.setScrollProperties(pageSz, 1, Math.max(1, int(tf.maxScrollV)));
                    } catch (se1:Error) {
                    }
                    try {
                        win.m_scrollBar.position = tf.scrollV;
                    } catch (se2:Error) {
                    }
                }
            } catch (e2:Error) {
            }
        }

        private static function formatBody(kind:String, a1:String, a2:String, a3:String):String {
            var e1:String = esc(a1);
            var e2:String = esc(a2);
            var e3:String = esc(a3);
            var dash:String = fc(COL_TEXT, " - ");

            if (kind == "AB" || kind == "SP" || kind == "IT") {
                // a1 = ability/spell/item name, a2 = status ("Ready", "12s", "Not learned yet", ...), a3 = tag ("OK", "CD", "WARN", "NONE")
                if (a2 == "" || a3 == "NONE") {
                    return fc(COL_ITEM, e1);
                }
                var stCol:String = COL_CD;
                if (a3 == "OK") stCol = COL_READY;
                else if (a3 == "DEAD") stCol = COL_DEAD;
                return fc(COL_ITEM, e1) + dash + fc(stCol, e2);
            }

            if (kind == "SH") {
                // a1 = item name, a2 = needed Vim ("0" -> Can purchase, ">0" -> Needs X Vim to purchase)
                var need:int = parseInt(a2, 10);
                if (isNaN(need) || need <= 0) {
                    return fc(COL_READY, "Can purchase ") + fc(COL_ITEM, e1);
                }
                return fc(COL_TEXT, "Needs ") + fc(COL_VIM, esc(fmtNum(need)) + " Vim") + fc(COL_TEXT, " to purchase ") + fc(COL_ITEM, e1);
            }

            if (kind == "HP") {
                // a1 = pct, a2 = "540 / 633"
                var pct:int = parseInt(a1, 10);
                var hpCol:String = pct >= 50 ? COL_READY : (pct >= 25 ? COL_MED : COL_DEAD);
                return fc(COL_TEXT, "Health: ") + fc(hpCol, e1 + "%") + fc(COL_TEXT, " (" + e2 + ")");
            }

            if (kind == "RS") {
                // a1 = pct, a2 = "110 / 260", a3 = label ("Resource")
                var rLbl:String = a3 != "" ? e3 : "Resource";
                return fc(COL_TEXT, rLbl + ": ") + fc(COL_RES, e1 + "%") + fc(COL_TEXT, " (" + e2 + ")");
            }

            if (kind == "XP") {
                // a1 = level, a2 = pct to next ("" if max)
                if (a2 == "" || a2 == "MAX") {
                    return fc(COL_TEXT, "Level ") + fc(COL_ITEM, e1) + fc(COL_TEXT, " (Max)");
                }
                var nxt:int = parseInt(a1, 10) + 1;
                return fc(COL_TEXT, "Level ") + fc(COL_ITEM, e1) + fc(COL_TEXT, " (" + e2 + "% to Level " + String(nxt) + ")");
            }

            if (kind == "VM") {
                // a1 = current vim
                return fc(COL_TEXT, "Current Vim: ") + fc(COL_VIM, e1);
            }

            if (kind == "ST") {
                // Shaper stat from bottom-left stats panel: a1 = stat name, a2 = value
                return fc(COL_TEXT, e1 + ": ") + fc(COL_ITEM, e2);
            }

            if (kind == "RC") {
                // Recall button ping: a1 = "Recall" | "Currently recalling", a2 = "" | "ACTIVE"
                return fc(a2 == "ACTIVE" ? COL_READY : COL_ITEM, e1);
            }

            if (kind == "MS") {
                // a1 = ping ms
                var ms:int = parseInt(a1, 10);
                var pCol:String = ms <= 70 ? COL_READY : (ms <= 140 ? COL_MED : COL_DEAD);
                return fc(COL_TEXT, "Ping: ") + fc(pCol, e1 + " ms");
            }

            if (kind == "VQ") {
                // Vanquish true damage ping (own buff bar or own shaper in top-left TargetBuffs):
                // "Vanquish (330)" with yellow name + parentheses and white damage value inside
                if (a2 != "") {
                    return fc(COL_ITEM, e1 + " (") + fc(COL_CD, e2) + fc(COL_ITEM, ")");
                }
                return fc(COL_ITEM, e1);
            }

            if (kind == "BF") {
                // a1 = buff name (with optional stacks), a2 = remaining ("45s", "1:20", or ""),
                // a3 = "" (own/self buff), "A:<Shaper>" (ally), "E:<Shaper>" (enemy), "N:<Unit>" (NPC), or raw name
                var bfPrefix:String = "";
                if (a3 != "") {
                    if (a3.indexOf("E:") == 0) {
                        bfPrefix = fc(COL_ENEMY, "Enemy " + esc(a3.substring(2))) + dash;
                    } else if (a3.indexOf("A:") == 0) {
                        bfPrefix = fc(COL_ALLY, esc(a3.substring(2))) + dash;
                    } else if (a3.indexOf("N:") == 0) {
                        bfPrefix = fc(COL_TEXT, esc(a3.substring(2))) + dash;
                    } else {
                        bfPrefix = fc(COL_TEXT, e3) + dash;
                    }
                }
                if (a2 == "") {
                    return bfPrefix + fc(COL_ITEM, e1);
                }
                return bfPrefix + fc(COL_ITEM, e1) + dash + fc(COL_CD, e2);
            }

            if (kind == "AR") {
                // Ally Ultimate: a1 = ally shaper, a2 = status ("Ready" / "38s" / "Not learned yet" / "On cooldown"), a3 = "OK"|"CD"
                var rCol:String = (a3 == "OK") ? COL_READY : COL_CD;
                return fc(COL_ALLY, e1) + " " + fc(COL_ITEM, "(R)") + dash + fc(rCol, e2);
            }

            if (kind == "AS") {
                // Ally Spell on Tab: a1 = ally shaper, a2 = spell name, a3 = status ("Ready", "42s", or "")
                if (a3 == "") {
                    return fc(COL_ALLY, e1) + dash + fc(COL_ITEM, e2);
                }
                var asCol:String = (a3 == "Ready") ? COL_READY : COL_CD;
                return fc(COL_ALLY, e1) + dash + fc(COL_ITEM, e2) + dash + fc(asCol, e3);
            }

            if (kind == "ES") {
                // Enemy Spell on Tab (strict League rule: no secret CD revealed, timestamp does the tracking)
                return fc(COL_ENEMY, "Enemy " + e1) + dash + fc(COL_ITEM, e2);
            }

            if (kind == "AI") {
                // Ally Item on Tab: a1 = ally shaper, a2 = item name, a3 = optional cd ("34s" for self)
                if (a3 != "") {
                    return fc(COL_ALLY, e1) + dash + fc(COL_ITEM, e2) + dash + fc(COL_CD, e3);
                }
                return fc(COL_ALLY, e1) + dash + fc(COL_ITEM, e2);
            }

            if (kind == "EI") {
                // Enemy Item on Tab
                return fc(COL_ENEMY, "Enemy " + e1) + dash + fc(COL_ITEM, e2);
            }

            if (kind == "RL") {
                // Shaper Role on Tab, ShaperPanel, or TargetPanel (Gladiator, Tactician, Hunter, Predator): a1 = shaper, a2 = role, a3 = "A"|"E"
                var roleWho:String = (a3 == "E") ? fc(COL_ENEMY, "Enemy " + e1) : fc(COL_ALLY, e1);
                return roleWho + dash + fc(COL_ITEM, e2);
            }

            if (kind == "LD") {
                // Spiritstone Loadout passives: a1 = shaper, a2 = "Duelist, Hoplite" | "No Spiritstone passive", a3 = "S"|"A"|"E"
                var ldCol:String = (a2 == "No Spiritstone passive") ? COL_TEXT : COL_ITEM;
                if (a3 == "S" || a1 == "") {
                    return fc(ldCol, e2);
                }
                var ldWho:String = (a3 == "E") ? fc(COL_ENEMY, "Enemy " + e1) : fc(COL_ALLY, e1);
                return ldWho + dash + fc(ldCol, e2);
            }

            if (kind == "THP") {
                // Target Health (TargetPanel): a1 = unit/shaper name, a2 = "65|420 / 645", a3 = "A"|"E"|"N"
                var thWho:String = (a3 == "E") ? fc(COL_ENEMY, "Enemy " + e1) : ((a3 == "N") ? fc(COL_ITEM, e1) : fc(COL_ALLY, e1));
                var thSep:int = a2.indexOf("|");
                var thPctStr:String = thSep >= 0 ? a2.substr(0, thSep) : a2;
                var thNumStr:String = thSep >= 0 ? a2.substr(thSep + 1) : "";
                var thPct:int = parseInt(thPctStr, 10);
                var thCol:String = thPct >= 50 ? COL_READY : (thPct >= 25 ? COL_MED : COL_DEAD);
                return thWho + dash + fc(COL_TEXT, "Health: ") + fc(thCol, esc(thPctStr) + "%") + (thNumStr != "" ? fc(COL_TEXT, " (" + esc(thNumStr) + ")") : "");
            }

            if (kind == "TRS") {
                // Target Resource (TargetPanel): a1 = unit/shaper name, a2 = "40|100 / 250", a3 = "A"|"E"|"N"
                var trWho:String = (a3 == "E") ? fc(COL_ENEMY, "Enemy " + e1) : ((a3 == "N") ? fc(COL_ITEM, e1) : fc(COL_ALLY, e1));
                var trSep:int = a2.indexOf("|");
                var trPctStr:String = trSep >= 0 ? a2.substr(0, trSep) : a2;
                var trNumStr:String = trSep >= 0 ? a2.substr(trSep + 1) : "";
                return trWho + dash + fc(COL_TEXT, "Resource: ") + fc(COL_RES, esc(trPctStr) + "%") + (trNumStr != "" ? fc(COL_TEXT, " (" + esc(trNumStr) + ")") : "");
            }

            if (kind == "RP") {
                // Shaper/Unit Portrait / Level on Tab, Side Panel, or TargetPanel:
                // a1 = name, a2 = status ("Alive", "Respawning in 24s", "12"), a3 = "A_OK"|"A_DEAD"|"A_LVL"|"E_OK"|"E_DEAD"|"E_LVL"|"N_OK"|"N_DEAD"|"N_LVL"
                var rpSide:String = a3.charAt(0);
                var who:String = (rpSide == "E") ? fc(COL_ENEMY, "Enemy " + e1) : ((rpSide == "N") ? fc(COL_ITEM, e1) : fc(COL_ALLY, e1));
                if (a3 == "A_LVL" || a3 == "E_LVL" || a3 == "N_LVL") {
                    return who + dash + fc(COL_TEXT, "Level ") + fc(COL_ITEM, e2);
                }
                var rpCol:String = (a3 == "A_OK" || a3 == "E_OK" || a3 == "N_OK") ? COL_READY : COL_DEAD;
                return who + dash + fc(rpCol, e2);
            }

            if (kind == "OB") {
                // Objective: a1 = "Parasite" | "Spirit Well", a2 = status, a3 = "OK"|"CD"|"ALLY"|"ENEMY"
                var obCol:String = COL_CD;
                if (a3 == "OK") obCol = COL_READY;
                else if (a3 == "ALLY") obCol = COL_ALLY;
                else if (a3 == "ENEMY") obCol = COL_ENEMY;
                return fc(COL_ITEM, e1) + dash + fc(obCol, e2);
            }

            return fc(COL_TEXT, e1);
        }

        private static function fc(col:String, inner:String):String {
            return "<font color=\"" + col + "\">" + inner + "</font>";
        }

        private static function esc(s:String):String {
            if (s == null || s == "") {
                return "";
            }
            var out:String = s;
            if (out.indexOf("&") >= 0) out = out.split("&").join("&amp;");
            if (out.indexOf("<") >= 0) out = out.split("<").join("&lt;");
            if (out.indexOf(">") >= 0) out = out.split(">").join("&gt;");
            if (out.indexOf("\"") >= 0) out = out.split("\"").join("&quot;");
            return out;
        }

        private static function fmtNum(n:int):String {
            var s:String = String(n);
            if (s.length <= 3) return s;
            var out:String = "";
            var cnt:int = 0;
            for (var i:int = s.length - 1; i >= 0; i--) {
                if (cnt > 0 && cnt % 3 == 0) {
                    out = "," + out;
                }
                out = s.charAt(i) + out;
                cnt++;
            }
            return out;
        }
    }
}
