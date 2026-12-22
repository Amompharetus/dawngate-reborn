package {
    import flash.display.DisplayObject;
    import flash.display.DisplayObjectContainer;
    import flash.display.MovieClip;
    import flash.display.Sprite;
    import flash.events.Event;
    import flash.events.KeyboardEvent;
    import flash.events.MouseEvent;
    import flash.events.TextEvent;
    import flash.geom.Point;
    import flash.geom.Rectangle;
    import flash.system.System;
    import flash.text.TextField;
    import flash.text.TextFieldAutoSize;
    import flash.text.TextFieldType;
    import flash.text.TextFormat;
    import flash.text.TextLineMetrics;
    import flash.utils.Dictionary;
    import flash.utils.getDefinitionByName;
    import flash.utils.getQualifiedClassName;
    import flash.utils.getTimer;

    /**
     * LobbyChatCopy — injected into UI/Scaleform/Global/Chat.gfx (char_id 2007).
     *
     * Out-of-game chats only (public chatrooms, whispers, party/group, Versus/PvP lobby,
     * Practice lobby, Custom lobby, Shaper Select, Post-Game lobby):
     *  1. Right-click any user message -> compact dark/white "Copy Text" button that copies
     *     ONLY the message after ": " (never the sender name).
     *  2. Hold left-click and drag (top-down or bottom-up) -> draws a crisp blue highlight
     *     overlay over the selected messages/names/conversation without touching Scaleform's
     *     unstable native TextField.setSelection (100% crash-free!). Press Ctrl+C to copy
     *     the entire highlighted selection.
     *
     * Strictly disabled for in-game chat (GameChatWindow) and whenever a match is active.
     */
    public class LobbyChatCopy extends MovieClip {
        private static const CHAT_MANAGER:String = "maxis.chat.manager.ChatManager";
        private static const MOUSE_EVENT_EX:String = "scaleform.gfx.MouseEventEx";
        private static const CHAT_CONTEXT_GAME_CHAT:int = 5;
        private static const POLL_FRAMES:int = 10;
        private static const KEY_A:uint = 65;
        private static const KEY_C:uint = 67;
        private static const KEY_ESC:uint = 27;
        private static const DRAG_THRESHOLD:Number = 4;

        private static const USER_MSG_RE:RegExp = /^(?:(?:From|To)\s+)?(?:\[[^\]]+\]\s+)?\[[^\]]+\](?:\s+\([^)]+\))?:\s+(.*)$/i;

        private static const LOBBY_WINDOW_PROPS:Array = [
            "m_customGameChat",
            "m_practiceGameChat",
            "m_postGameChat",
            "m_pvpLobbyChat",
            "m_shaperSelectChat"
        ];

        private var hooked:Dictionary = new Dictionary(true);
        private var hookedInputs:Dictionary = new Dictionary(true);
        private var chatToInput:Dictionary = new Dictionary(true);
        private var stageBound:Boolean = false;
        private var frames:int = 0;
        private var pending:Object = null; // {text:String, stageX:Number, stageY:Number, tf:TextField, wait:int}

        // Cached embedded font copied from m_chatText so text always renders crisp white
        private var chatFontName:String = "$Body";
        private var chatEmbedFonts:Boolean = true;

        // Crash-free custom drag selection state + visual blue highlight overlay
        private var mouseDownActive:Boolean = false;
        private var dragStarted:Boolean = false;
        private var downStageX:Number = 0;
        private var downStageY:Number = 0;
        private var dragTf:TextField = null;
        private var dragAnchor:int = -1;

        private var selTf:TextField = null;
        private var selStart:int = 0;
        private var selEnd:int = 0;
        private var selOverlay:Sprite = null;
        private var selLastScrollV:int = -1;
        private var inputOverlay:Sprite = null;
        private var lastInTf:TextField = null;
        private var lastInS0:int = -1;
        private var lastInS1:int = -1;
        private var lastInText:String = "";
        private var lastInScrollH:int = -1;
        private var ctrlDown:Boolean = false;
        private var deferredCopy:String = null;
        private var deferredCopyFrames:int = 0;

        // Compact dark/white right-click menu
        private var customMenu:Sprite = null;
        private var lastCopyAt:int = -1000;

        // Subtle "Copied!" toast near cursor
        private var toast:Sprite = null;
        private var toastUntil:int = 0;
        private var toastFadeStart:int = 0;

        public function LobbyChatCopy() {
            super();
            mouseEnabled = false;
            mouseChildren = false;
            addEventListener(Event.ENTER_FRAME, onFrame);
        }

        private function isInMatch():Boolean {
            try {
                var cmCls:Object = getDefinitionByName(CHAT_MANAGER);
                var cm:Object = cmCls["GetChatManager"]();
                if (cm != null && int(cm["GetContext"]()) == CHAT_CONTEXT_GAME_CHAT) {
                    return true;
                }
            } catch (err:Error) {}
            try {
                var ig:Object = root != null ? root["m_inGameChat"] : null;
                if (ig != null && ig["IsActivated"] != null && Boolean(ig["IsActivated"]())) {
                    return true;
                }
            } catch (err2:Error) {}
            return false;
        }

        private function isGameChatObject(obj:Object):Boolean {
            if (obj == null) return false;
            try {
                if (root != null && obj === root["m_inGameChat"]) return true;
            } catch (err:Error) {}
            try {
                var qn:String = getQualifiedClassName(obj);
                if (qn != null && qn.indexOf("GameChatWindow") >= 0) return true;
            } catch (err2:Error) {}
            return false;
        }

        private function isDescendantOfGameChat(d:DisplayObject):Boolean {
            var cur:DisplayObject = d;
            while (cur != null) {
                if (isGameChatObject(cur)) return true;
                cur = cur.parent;
            }
            return false;
        }

        private function captureFontFrom(tf:TextField):void {
            if (tf == null) return;
            try {
                var fmt:TextFormat = tf.defaultTextFormat;
                if (fmt != null && fmt.font != null && fmt.font.length > 0) {
                    chatFontName = fmt.font;
                    chatEmbedFonts = tf.embedFonts;
                }
            } catch (err:Error) {}
        }

        private function bindStage():void {
            if (stageBound || stage == null) return;
            stageBound = true;
            // High-priority strong listeners in both capture and bubble phases
            stage.addEventListener(KeyboardEvent.KEY_DOWN, onStageKeyDown, true, 999999, false);
            stage.addEventListener(KeyboardEvent.KEY_DOWN, onStageKeyDown, false, 999999, false);
            stage.addEventListener(KeyboardEvent.KEY_UP, onStageKeyUp, true, 999999, false);
            stage.addEventListener(KeyboardEvent.KEY_UP, onStageKeyUp, false, 999999, false);
            stage.addEventListener(Event.COPY, onCopyEvent, true, 999999, false);
            stage.addEventListener(Event.COPY, onCopyEvent, false, 999999, false);
            stage.addEventListener(MouseEvent.MOUSE_DOWN, onStageMouseDown, true, 0, false);
            stage.addEventListener(MouseEvent.MOUSE_MOVE, onStageMouseMove, false, 0, false);
            stage.addEventListener(MouseEvent.MOUSE_UP, onStageMouseUp, false, 0, false);
            stage.addEventListener(MouseEvent.CLICK, onStageRightClick, false, 0, false);
        }

        private function getHighlightedSelection():String {
            if (selTf == null || selTf.stage == null || isDescendantOfGameChat(selTf) || selEnd <= selStart) {
                return null;
            }
            var raw:String = selTf.text;
            if (raw == null || selStart >= raw.length) return null;
            var hi:int = Math.min(selEnd, raw.length);
            // Build clean string without RegExp (avoids Scaleform AVM2 RegExp buffer bugs)
            var out:String = "";
            for (var i:int = selStart; i < hi; i++) {
                var code:Number = raw.charCodeAt(i);
                if (code == 13) {
                    if (i + 1 < hi && raw.charCodeAt(i + 1) == 10) i++;
                    out += "\n";
                } else if (code == 10 || code == 9 || code >= 32) {
                    out += raw.charAt(i);
                }
            }
            var a:int = 0;
            var b:int = out.length;
            while (a < b && out.charCodeAt(a) == 10) a++;
            while (b > a && out.charCodeAt(b - 1) == 10) b--;
            return b > a ? out.substring(a, b) : null;
        }

        private function triggerSelectionCopy():void {
            if (isInMatch()) return;
            var now:int = getTimer();
            if (now - lastCopyAt < 120) return;
            var sub:String = getHighlightedSelection();
            if (sub != null) {
                lastCopyAt = now;
                copyText(sub);
            }
        }

        private function onCopyEvent(e:Event):void {
            if (isInMatch()) return;
            if (selTf != null && selEnd > selStart) {
                triggerSelectionCopy();
                // Single-frame deferred re-apply in case Scaleform native input Ctrl+C overwrites clipboard
                var sub:String = getHighlightedSelection();
                if (sub != null) {
                    deferredCopy = sub;
                    deferredCopyFrames = 1;
                }
            }
        }

        private function onStageKeyUp(e:KeyboardEvent):void {
            if (e.keyCode == 17) {
                ctrlDown = false;
            }
        }

        private function onStageKeyDown(e:KeyboardEvent):void {
            if (e.keyCode == 17) {
                ctrlDown = true;
                return;
            }
            if (e.keyCode == KEY_ESC) {
                closeCustomMenu();
                clearSelection();
                return;
            }
            if (isInMatch()) return;
            var hasCtrl:Boolean = e.ctrlKey || ctrlDown;

            // Ctrl+A inside any lobby chat input box -> select all typed text
            if (hasCtrl && (e.keyCode == KEY_A || e.charCode == 1 || e.charCode == 97 || e.charCode == 65)) {
                var foc:TextField = (stage != null ? stage.focus as TextField : null);
                if (foc != null && foc.type == TextFieldType.INPUT && !isDescendantOfGameChat(foc)) {
                    try {
                        foc.selectable = true;
                        foc.setSelection(0, foc.text.length);
                        e.preventDefault();
                        e.stopImmediatePropagation();
                    } catch (errA:Error) {}
                    return;
                }
            }

            if ((hasCtrl || e.charCode == 3) && (e.keyCode == KEY_C || e.charCode == 3 || e.charCode == 99 || e.charCode == 67)) {
                // If user has an active selection inside a chat input box, let native Ctrl+C copy it
                var fCopy:TextField = (stage != null ? stage.focus as TextField : null);
                if (fCopy != null && hookedInputs[fCopy] != null && fCopy.selectionEndIndex > fCopy.selectionBeginIndex) {
                    return;
                }
                triggerSelectionCopy();
                var subC:String = getHighlightedSelection();
                if (subC != null) {
                    deferredCopy = subC;
                    deferredCopyFrames = 1;
                }
            }
        }

        private function onStageRightClick(e:MouseEvent):void {
            if (isInMatch()) return;
            if (!("buttonIdx" in e) || int(e["buttonIdx"]) != getRightButtonIndex()) return;
            if (pending != null) return;
            // If user has an active drag selection and right-clicks anywhere, offer "Copy Text" for the selection!
            var sub:String = getHighlightedSelection();
            if (sub != null) {
                pending = {
                    text: sub,
                    stageX: e.stageX,
                    stageY: e.stageY,
                    tf: selTf,
                    isSel: true,
                    wait: 2
                };
            }
        }

        private function onStageMouseDown(e:MouseEvent):void {
            var t:DisplayObject = e.target as DisplayObject;
            if (customMenu != null) {
                if (t == null || (t !== customMenu && !customMenu.contains(t))) {
                    closeCustomMenu();
                }
            }
            // Clicking outside the selected chat TextField (and outside our Copy Text menu) clears the highlight
            var isRight:Boolean = ("buttonIdx" in e) && int(e["buttonIdx"]) == getRightButtonIndex();
            var onMenu:Boolean = customMenu != null && t != null && (t === customMenu || customMenu.contains(t));
            if (!isRight && !onMenu && selTf != null && t !== selTf) {
                clearSelection();
            }
        }

        private function onChatMouseDown(e:MouseEvent):void {
            if (isInMatch()) return;
            var isRight:Boolean = ("buttonIdx" in e) && int(e["buttonIdx"]) == getRightButtonIndex();
            if (isRight) return;

            var tf:TextField = e.currentTarget as TextField;
            if (tf == null || tf.stage == null || isDescendantOfGameChat(tf)) return;
            captureFontFrom(tf);

            var pt:Point = tf.globalToLocal(new Point(e.stageX, e.stageY));
            var idx:int = charIndexAtPointClamped(tf, pt.x, pt.y);
            if (idx < 0) {
                clearSelection();
                return;
            }

            mouseDownActive = true;
            dragStarted = false;
            downStageX = e.stageX;
            downStageY = e.stageY;
            dragTf = tf;
            dragAnchor = idx;
            clearSelection();
        }

        private function onStageMouseMove(e:MouseEvent):void {
            if (!mouseDownActive || dragTf == null || dragTf.stage == null || isInMatch()) {
                return;
            }
            if (!dragStarted) {
                var dx:Number = e.stageX - downStageX;
                var dy:Number = e.stageY - downStageY;
                if (dx * dx + dy * dy < DRAG_THRESHOLD * DRAG_THRESHOLD) {
                    return;
                }
                dragStarted = true;
            }

            var pt:Point = dragTf.globalToLocal(new Point(e.stageX, e.stageY));
            var curIdx:int = charIndexAtPointClamped(dragTf, pt.x, pt.y);
            if (curIdx < 0) return;

            selTf = dragTf;
            selStart = Math.min(dragAnchor, curIdx);
            selEnd = Math.max(dragAnchor, curIdx);
            drawSelectionHighlight();
        }

        private function onStageMouseUp(e:MouseEvent):void {
            if (!mouseDownActive) return;
            mouseDownActive = false;
            dragStarted = false;
            dragTf = null;
            dragAnchor = -1;
            if (selEnd <= selStart) {
                clearSelection();
            } else if (stage != null && selTf != null) {
                // Focus this chat window's OWN native m_textInput (never crashes ChatManager!)
                // so Dawngate's C++ host routes Ctrl+C to Chat.gfx!
                var inTf:TextField = chatToInput[selTf] as TextField;
                if (inTf != null && inTf.stage != null) {
                    try {
                        stage.focus = inTf;
                        var endPos:int = inTf.text != null ? inTf.text.length : 0;
                        inTf.setSelection(endPos, endPos);
                    } catch (errF:Error) {}
                }
            }
        }

        private function clearSelection():void {
            selTf = null;
            selStart = 0;
            selEnd = 0;
            selLastScrollV = -1;
            if (selOverlay != null) {
                selOverlay.graphics.clear();
                if (selOverlay.parent != null) {
                    selOverlay.parent.removeChild(selOverlay);
                }
                selOverlay = null;
            }
        }

        private function drawSelectionHighlight():void {
            if (selTf == null || selTf.parent == null || selTf.stage == null || selEnd <= selStart) {
                if (selOverlay != null) selOverlay.graphics.clear();
                return;
            }
            var raw:String = selTf.text;
            if (raw == null || raw.length == 0) return;

            var p:DisplayObjectContainer = selTf.parent;
            if (selOverlay == null) {
                selOverlay = new Sprite();
                selOverlay.mouseEnabled = false;
                selOverlay.mouseChildren = false;
            }
            if (selOverlay.parent !== p) {
                p.addChild(selOverlay);
            }
            // Place right above selTf so the translucent highlight is clearly visible
            try {
                var idx:int = p.getChildIndex(selTf);
                p.setChildIndex(selOverlay, Math.min(p.numChildren - 1, idx + 1));
            } catch (errZ:Error) {}

            selOverlay.x = selTf.x;
            selOverlay.y = selTf.y;
            selOverlay.graphics.clear();

            var s0:int = Math.max(0, Math.min(selStart, raw.length - 1));
            var s1:int = Math.max(s0 + 1, Math.min(selEnd, raw.length));
            var startLine:int = selTf.getLineIndexOfChar(s0);
            var endLine:int = selTf.getLineIndexOfChar(Math.min(s1 - 1, raw.length - 1));
            if (startLine < 0 || endLine < 0) return;

            var firstVis:int = Math.max(0, selTf.scrollV - 1);
            var lastVis:int = Math.min(selTf.numLines - 1, Math.max(firstVis, selTf.bottomScrollV - 1));
            selLastScrollV = selTf.scrollV;

            var yAcc:Number = 2;
            for (var li:int = firstVis; li <= lastVis; li++) {
                var lm:TextLineMetrics = null;
                try {
                    lm = selTf.getLineMetrics(li);
                } catch (errLm:Error) {}
                var lh:Number = lm != null && lm.height > 4 ? lm.height : 16;
                var lw:Number = lm != null && lm.width > 0 ? lm.width : 0;
                var lx:Number = lm != null ? lm.x : 2;

                if (li >= startLine && li <= endLine && yAcc < selTf.height) {
                    var lineOff:int = selTf.getLineOffset(li);
                    var lineLen:int = selTf.getLineLength(li);
                    var visLen:int = lineLen;
                    while (visLen > 0 && (raw.charAt(lineOff + visLen - 1) == "\r" || raw.charAt(lineOff + visLen - 1) == "\n")) {
                        visLen--;
                    }
                    if (visLen > 0 && lw > 0) {
                        var cStart:int = (li == startLine) ? Math.max(0, s0 - lineOff) : 0;
                        var cEnd:int = (li == endLine) ? Math.min(visLen, s1 - lineOff) : visLen;
                        if (cEnd > cStart) {
                            // Pure line-metrics highlight (NEVER call getCharBoundaries, which can crash Scaleform C++ on HTML lines)
                            var x0:Number = lx + (lw * (cStart / Number(visLen)));
                            var x1:Number = lx + (lw * (cEnd / Number(visLen)));

                            x0 = Math.max(0, Math.min(selTf.width, x0));
                            x1 = Math.max(x0 + 3, Math.min(selTf.width, x1));
                            var drawH:Number = Math.min(lh, selTf.height - yAcc);
                            if (drawH > 1) {
                                selOverlay.graphics.beginFill(0x3399FF, 0.36);
                                selOverlay.graphics.drawRect(x0, yAcc, x1 - x0, drawH);
                                selOverlay.graphics.endFill();
                            }
                        }
                    }
                }
                yAcc += lh;
            }
        }

        private static function charIndexAtPointClamped(tf:TextField, lx:Number, ly:Number):int {
            var raw:String = tf.text;
            if (raw == null || raw.length == 0 || tf.numLines <= 0) return -1;

            try {
                var firstVis:int = Math.max(0, Math.min(tf.numLines - 1, tf.scrollV - 1));
                var lastVis:int = Math.max(firstVis, Math.min(tf.numLines - 1, tf.bottomScrollV - 1));

                if (ly < 2) {
                    return tf.getLineOffset(firstVis);
                }

                // Walk visible lines using getLineMetrics (100% crash-free and handles last line + end-of-line accurately!)
                var yAcc:Number = 2;
                for (var li:int = firstVis; li <= lastVis; li++) {
                    var lm:TextLineMetrics = null;
                    try {
                        lm = tf.getLineMetrics(li);
                    } catch (errLm:Error) {}
                    var lh:Number = (lm != null && lm.height > 4) ? lm.height : 16;
                    var lw:Number = (lm != null && lm.width > 0) ? lm.width : 0;
                    var lx0:Number = (lm != null) ? lm.x : 2;

                    if (ly < yAcc + lh) {
                        var lOff:int = tf.getLineOffset(li);
                        var lLen:int = tf.getLineLength(li);
                        var visLen:int = lLen;
                        while (visLen > 0 && (raw.charAt(lOff + visLen - 1) == "\r" || raw.charAt(lOff + visLen - 1) == "\n")) {
                            visLen--;
                        }
                        if (visLen <= 0 || lx <= lx0) {
                            return lOff;
                        }
                        if (lw <= 0 || lx >= lx0 + lw) {
                            // Past right end of line -> include the very last character on this line!
                            return Math.min(raw.length, lOff + visLen);
                        }
                        var rel:Number = (lx - lx0) / lw;
                        var approx:int = lOff + Math.round(visLen * rel);
                        return Math.max(lOff, Math.min(lOff + visLen, approx));
                    }
                    yAcc += lh;
                }

                // Below the last visible line -> clamp to the exact end of the last visible line (or raw.length)!
                var bOff:int = tf.getLineOffset(lastVis);
                var bLen:int = tf.getLineLength(lastVis);
                var bVis:int = bLen;
                while (bVis > 0 && (raw.charAt(bOff + bVis - 1) == "\r" || raw.charAt(bOff + bVis - 1) == "\n")) {
                    bVis--;
                }
                return Math.min(raw.length, bOff + bVis);
            } catch (err:Error) {}
            return -1;
        }

        private static function isEffectivelyVisible(d:DisplayObject):Boolean {
            var cur:DisplayObject = d;
            while (cur != null) {
                if (!cur.visible) return false;
                cur = cur.parent;
            }
            return true;
        }

        private function onFrame(e:Event):void {
            if (!stageBound && stage != null) {
                bindStage();
            }
            updateToast();
            if (deferredCopy != null) {
                try {
                    System.setClipboard(deferredCopy);
                } catch (errDc:Error) {}
                if (--deferredCopyFrames <= 0) {
                    deferredCopy = null;
                }
            }

            if (isInMatch()) {
                closeCustomMenu();
                clearSelection();
                clearInputHighlight();
                pending = null;
                mouseDownActive = false;
                dragStarted = false;
                dragTf = null;
            } else {
                updateInputHighlight();
                if (selTf != null && selEnd > selStart) {
                    if (selTf.stage == null || !isEffectivelyVisible(selTf)) {
                        clearSelection();
                    } else if (selTf.scrollV != selLastScrollV) {
                        drawSelectionHighlight();
                    }
                }
                if (pending != null) {
                    pending.wait--;
                    if (pending.wait <= 0) {
                        var p:Object = pending;
                        pending = null;
                        showCopyMenu(p.text, p.stageX, p.stageY, p.tf, Boolean(p.isSel));
                    }
                }
            }

            if (++frames < POLL_FRAMES) {
                return;
            }
            frames = 0;

            if (root == null || isInMatch()) {
                return;
            }
            scanAllLobbyWindows();
        }

        private function scanAllLobbyWindows():void {
            for (var i:int = 0; i < LOBBY_WINDOW_PROPS.length; i++) {
                try {
                    hookWindow(root[LOBBY_WINDOW_PROPS[i]]);
                } catch (err:Error) {}
            }
            try {
                var list:Object = root["m_chatWindows"];
                if (list != null && list["length"] != null) {
                    var n:int = int(list["length"]);
                    for (var j:int = 0; j < n; j++) {
                        hookWindow(list[j]);
                    }
                }
            } catch (err2:Error) {}
            try {
                var bar:DisplayObjectContainer = root["bottomBar"] as DisplayObjectContainer;
                if (bar != null) {
                    var nc:int = bar.numChildren;
                    for (var k:int = 0; k < nc; k++) {
                        var ch:Object = bar.getChildAt(k);
                        if (ch != null) {
                            hookWindow(ch);
                            if (ch["GetChatWindow"] is Function) {
                                hookWindow(ch["GetChatWindow"]());
                            }
                        }
                    }
                }
            } catch (err3:Error) {}
        }

        private function hookWindow(w:Object):void {
            if (w == null || isGameChatObject(w)) return;
            try {
                if (w["GetChatWindow"] is Function) {
                    var inner:Object = w["GetChatWindow"]();
                    if (inner != null && inner !== w) {
                        hookWindow(inner);
                    }
                }
            } catch (err0:Error) {}

            try {
                var tf:TextField = w["m_chatText"] as TextField;
                if (tf != null && !isDescendantOfGameChat(tf)) {
                    if (hooked[tf] == null) {
                        hooked[tf] = true;
                        captureFontFrom(tf);
                        tf.addEventListener(MouseEvent.MOUSE_DOWN, onChatMouseDown, false, 0, true);
                        tf.addEventListener(MouseEvent.CLICK, onChatTextClick, false, 0, true);
                    }
                }
            } catch (err:Error) {}

            // Hook chat input box (m_textInput) ONCE when staged — never mutate CLIK TextInput
            // properties mid-transition (prevents Scaleform lobby transition crashes).
            try {
                var ti:Object = w["m_textInput"];
                if (ti != null) {
                    var inTf:TextField = (ti is TextField) ? (ti as TextField) : (ti["textField"] as TextField);
                    if (inTf != null && inTf.stage != null && !isDescendantOfGameChat(inTf)) {
                        if (hookedInputs[inTf] == null) {
                            hookedInputs[inTf] = true;
                            inTf.addEventListener(TextEvent.TEXT_INPUT, onInputTextInput, false, 999999, true);
                            inTf.addEventListener(Event.CHANGE, onInputChange, false, 999999, true);
                        }
                        if (tf != null) {
                            chatToInput[tf] = inTf;
                        }
                    }
                }
            } catch (errIn:Error) {}
        }

        private function clearInputHighlight():void {
            lastInTf = null;
            lastInS0 = -1;
            lastInS1 = -1;
            lastInText = "";
            lastInScrollH = -1;
            if (inputOverlay != null) {
                inputOverlay.graphics.clear();
                if (inputOverlay.parent != null) {
                    inputOverlay.parent.removeChild(inputOverlay);
                }
                inputOverlay = null;
            }
        }

        private function updateInputHighlight():void {
            try {
                if (stage == null) {
                    clearInputHighlight();
                    return;
                }
                var foc:TextField = stage.focus as TextField;
                if (foc == null || hookedInputs[foc] == null || foc.stage == null || foc.parent == null || !isEffectivelyVisible(foc)) {
                    clearInputHighlight();
                    return;
                }
                var s0:int = foc.selectionBeginIndex;
                var s1:int = foc.selectionEndIndex;
                var txt:String = foc.text != null ? foc.text : "";
                if (s1 <= s0 || txt.length == 0) {
                    clearInputHighlight();
                    return;
                }
                if (foc === lastInTf && s0 == lastInS0 && s1 == lastInS1 && txt == lastInText && foc.scrollH == lastInScrollH) {
                    return;
                }
                lastInTf = foc;
                lastInS0 = s0;
                lastInS1 = s1;
                lastInText = txt;
                lastInScrollH = foc.scrollH;

                var p:DisplayObjectContainer = foc.parent;
                if (inputOverlay == null) {
                    inputOverlay = new Sprite();
                    inputOverlay.mouseEnabled = false;
                    inputOverlay.mouseChildren = false;
                }
                if (inputOverlay.parent !== p) {
                    p.addChild(inputOverlay);
                }
                try {
                    var idx:int = p.getChildIndex(foc);
                    p.setChildIndex(inputOverlay, Math.min(p.numChildren - 1, idx + 1));
                } catch (errZ:Error) {}

                inputOverlay.x = foc.x;
                inputOverlay.y = foc.y;
                inputOverlay.graphics.clear();

                var lm:TextLineMetrics = null;
                try {
                    lm = foc.getLineMetrics(0);
                } catch (errLm:Error) {}
                var lh:Number = (lm != null && lm.height > 4) ? lm.height : Math.min(18, foc.height - 2);
                var lw:Number = foc.textWidth > 0 ? foc.textWidth : ((lm != null && lm.width > 0) ? lm.width : (txt.length * 7));
                var lx0:Number = (lm != null ? lm.x : 2) - foc.scrollH;

                var n:Number = Number(txt.length);
                var x0:Number = lx0 + lw * (Math.max(0, s0) / n);
                var x1:Number = lx0 + lw * (Math.min(txt.length, s1) / n);
                x0 = Math.max(1, Math.min(foc.width - 1, x0));
                x1 = Math.max(x0 + 3, Math.min(foc.width - 1, x1));
                var y0:Number = Math.max(1, Math.round((foc.height - lh) * 0.5) - 1);
                var drawH:Number = Math.min(lh, foc.height - y0);
                if (drawH > 1) {
                    inputOverlay.graphics.beginFill(0x3399FF, 0.36);
                    inputOverlay.graphics.drawRect(x0, y0, x1 - x0, drawH);
                    inputOverlay.graphics.endFill();
                }
            } catch (errU:Error) {
                clearInputHighlight();
            }
        }

        private static function flattenNewlines(s:String):String {
            var out:String = "";
            var prevSpace:Boolean = false;
            for (var i:int = 0; i < s.length; i++) {
                var c:Number = s.charCodeAt(i);
                if (c == 13 || c == 10) {
                    if (!prevSpace) {
                        out += " ";
                        prevSpace = true;
                    }
                } else {
                    out += s.charAt(i);
                    prevSpace = false;
                }
            }
            return out;
        }

        private function onInputTextInput(e:TextEvent):void {
            // Only sanitize multi-character pastes containing newlines; NEVER intercept single Enter key!
            if (isInMatch() || e.text == null || e.text.length <= 1) return;
            if (e.text.indexOf("\r") >= 0 || e.text.indexOf("\n") >= 0) {
                var tf:TextField = e.currentTarget as TextField;
                if (tf != null && !tf.multiline) {
                    e.preventDefault();
                    var clean:String = flattenNewlines(e.text);
                    try {
                        tf.replaceSelectedText(clean);
                    } catch (errR:Error) {
                        tf.appendText(clean);
                    }
                }
            }
        }

        private function onInputChange(e:Event):void {
            if (isInMatch()) return;
            // Clear any sent-message highlight as soon as user starts typing in chat input
            if (selTf != null) {
                clearSelection();
            }
            var tf:TextField = e.currentTarget as TextField;
            if (tf != null && !tf.multiline && tf.text != null) {
                if (tf.text.indexOf("\r") >= 0 || tf.text.indexOf("\n") >= 0) {
                    tf.text = flattenNewlines(tf.text);
                }
            }
        }

        private function getRightButtonIndex():int {
            try {
                var cls:Object = getDefinitionByName(MOUSE_EVENT_EX);
                if (cls != null && cls["RIGHT_BUTTON"] != null) {
                    return int(cls["RIGHT_BUTTON"]);
                }
            } catch (err:Error) {}
            return 1;
        }

        private function onChatTextClick(e:MouseEvent):void {
            if (isInMatch()) return;
            if (!("buttonIdx" in e) || int(e["buttonIdx"]) != getRightButtonIndex()) {
                return;
            }
            var tf:TextField = e.currentTarget as TextField;
            if (tf == null || tf.stage == null || isDescendantOfGameChat(tf)) {
                return;
            }
            captureFontFrom(tf);

            // If user has an active drag selection, right-clicking copies ONLY the selected text
            var sub:String = getHighlightedSelection();
            if (sub != null) {
                pending = {
                    text: sub,
                    stageX: e.stageX,
                    stageY: e.stageY,
                    tf: tf,
                    isSel: true,
                    wait: 2
                };
                return;
            }

            // Otherwise, right-click ALWAYS copies ONLY the message body after ": " (never the sender name)
            var pt:Point = tf.globalToLocal(new Point(e.stageX, e.stageY));
            var msg:String = extractUserMessageAt(tf, pt.x, pt.y);
            if (msg == null || msg.length == 0) {
                return;
            }

            pending = {
                text: msg,
                stageX: e.stageX,
                stageY: e.stageY,
                tf: tf,
                isSel: false,
                wait: 2
            };
        }

        private function extractUserMessageAt(tf:TextField, lx:Number, ly:Number):String {
            var raw:String = tf.text;
            if (raw == null || raw.length == 0) return null;

            var charIdx:int = tf.getCharIndexAtPoint(lx, ly);
            if (charIdx < 0) {
                var lineIdx:int = tf.getLineIndexAtPoint(lx, ly);
                if (lineIdx < 0 && ly >= 0 && ly <= tf.height) {
                    lineIdx = tf.getLineIndexAtPoint(12, ly);
                }
                if (lineIdx >= 0 && lineIdx < tf.numLines) {
                    charIdx = tf.getLineOffset(lineIdx);
                }
            }
            if (charIdx < 0) return null;
            if (charIdx >= raw.length) charIdx = raw.length - 1;

            var ch:String = raw.charAt(charIdx);
            if ((ch == "\r" || ch == "\n") && charIdx > 0) {
                var prev:String = raw.charAt(charIdx - 1);
                if (prev != "\r" && prev != "\n") {
                    charIdx--;
                } else {
                    return null;
                }
            }

            var start:int = charIdx;
            while (start > 0) {
                var cPrev:String = raw.charAt(start - 1);
                if (cPrev == "\r" || cPrev == "\n") break;
                start--;
            }
            var end:int = charIdx;
            var len:int = raw.length;
            while (end < len) {
                var cCur:String = raw.charAt(end);
                if (cCur == "\r" || cCur == "\n") break;
                end++;
            }

            var para:String = raw.substring(start, end);
            if (para.length == 0) return null;

            var m:Array = USER_MSG_RE.exec(para);
            if (m == null || m.length < 2) return null;
            var body:String = String(m[1]);
            while (body.length > 0 && (body.charAt(body.length - 1) == "\r" || body.charAt(body.length - 1) == "\n")) {
                body = body.substring(0, body.length - 1);
            }
            return body.length > 0 ? body : null;
        }

        private function hasNativeMenuOptions(obj:DisplayObject):Boolean {
            if (obj == null || !obj.visible) return false;
            if (obj is TextField) {
                var t:String = (obj as TextField).text;
                if (t != null && t.replace(/\s+/g, "").length > 0) {
                    return true;
                }
                return false;
            }
            var dc:DisplayObjectContainer = obj as DisplayObjectContainer;
            if (dc != null) {
                var n:int = dc.numChildren;
                for (var i:int = 0; i < n; i++) {
                    if (hasNativeMenuOptions(dc.getChildAt(i))) {
                        return true;
                    }
                }
            }
            return false;
        }

        private function showCopyMenu(text:String, sx:Number, sy:Number, srcTf:TextField, forceCompact:Boolean):void {
            if (isInMatch() || text == null || text.length == 0) return;
            closeCustomMenu();
            captureFontFrom(srcTf);

            // Check Dawngate's native RCM manager
            try {
                var cmCls:Object = getDefinitionByName(CHAT_MANAGER);
                var cm:Object = cmCls["GetChatManager"]();
                var rcmMgr:Object = cm != null ? cm["GetRightClickManager"]() : null;
                if (rcmMgr != null) {
                    var clip:DisplayObjectContainer = rcmMgr["GetClip"]() as DisplayObjectContainer;
                    if (clip != null && clip.numChildren > 0) {
                        var hasRealMenu:Boolean = false;
                        for (var i:int = clip.numChildren - 1; i >= 0; i--) {
                            var child:Object = clip.getChildAt(i);
                            if (child != null && ("AttachCallback" in child) && ("FinishedSetup" in child)) {
                                // Only append to native menu if it actually has real player options (Whisper/Friend/Block)
                                // AND we're not forcing compact mode for a drag-selection copy!
                                var dc:DisplayObject = child as DisplayObject;
                                if (!forceCompact && hasNativeMenuOptions(dc)) {
                                    child["AttachCallback"]("Copy Text", onCopyMeta, text);
                                    child["FinishedSetup"]();
                                    hasRealMenu = true;
                                    break;
                                }
                            }
                        }
                        if (hasRealMenu) return;
                        // Close any empty native RCM (e.g. right-clicking your own [Name]:) so our compact box shows cleanly!
                        rcmMgr["CloseRightClickMenus"]();
                    }
                }
            } catch (err:Error) {}

            // Compact dark background + crisp white "Copy Text"
            openCompactMenu("Copy Text", text, sx, sy);
        }

        private function makeChatLabel(txt:String, size:int, color:uint):TextField {
            var tf:TextField = new TextField();
            tf.selectable = false;
            tf.mouseEnabled = false;
            tf.embedFonts = chatEmbedFonts;
            tf.autoSize = TextFieldAutoSize.LEFT;
            tf.defaultTextFormat = new TextFormat(chatFontName, size, color, false);
            tf.text = txt;
            return tf;
        }

        private function openCompactMenu(label:String, text:String, sx:Number, sy:Number):void {
            if (stage == null) return;
            var sp:Sprite = new Sprite();
            var tf:TextField = makeChatLabel(label, 12, 0xFFFFFF);

            var w:Number = Math.max(76, Math.ceil(tf.textWidth) + 18);
            var h:Number = 22;
            tf.x = Math.round((w - tf.textWidth) * 0.5) - 1;
            tf.y = Math.round((h - tf.textHeight) * 0.5) - 2;

            var drawBg:Function = function (hover:Boolean):void {
                sp.graphics.clear();
                sp.graphics.beginFill(hover ? 0x1E1E1E : 0x0A0A0A, 0.96);
                sp.graphics.lineStyle(1, hover ? 0x666666 : 0x363636, 1.0);
                sp.graphics.drawRect(0, 0, w, h);
                sp.graphics.endFill();
            };
            drawBg(false);
            sp.addChild(tf);
            sp.buttonMode = true;
            sp.mouseChildren = false;
            sp.addEventListener(MouseEvent.ROLL_OVER, function (e:MouseEvent):void { drawBg(true); });
            sp.addEventListener(MouseEvent.ROLL_OUT, function (e:MouseEvent):void { drawBg(false); });
            sp.addEventListener(MouseEvent.CLICK, function (e:MouseEvent):void {
                e.stopPropagation();
                closeCustomMenu();
                copyText(text);
            });

            var mx:Number = sx;
            var my:Number = sy;
            if (mx + w > stage.stageWidth - 6) mx = stage.stageWidth - w - 6;
            if (my + h > stage.stageHeight - 6) my = stage.stageHeight - h - 6;
            sp.x = Math.max(4, mx);
            sp.y = Math.max(4, my);

            stage.addChild(sp);
            customMenu = sp;
        }

        private function closeCustomMenu():void {
            if (customMenu != null) {
                if (customMenu.parent != null) customMenu.parent.removeChild(customMenu);
                customMenu = null;
            }
        }

        private function onCopyMeta(meta:Object):void {
            copyText(meta != null ? String(meta) : "");
        }

        private function copyText(text:String):void {
            if (isInMatch() || text == null || text.length == 0) return;
            try {
                System.setClipboard(text);
                showToast("Copied!");
            } catch (err:Error) {}
        }

        private function showToast(label:String):void {
            if (stage == null) return;
            try {
                if (toast != null && toast.parent != null) {
                    toast.parent.removeChild(toast);
                }
                var sp:Sprite = new Sprite();
                sp.mouseEnabled = false;
                sp.mouseChildren = false;

                var tf:TextField = makeChatLabel(label, 12, 0xFFFFFF);
                tf.x = 7;
                tf.y = 2;

                var w:Number = Math.ceil(tf.textWidth) + 16;
                var h:Number = Math.ceil(tf.textHeight) + 6;

                sp.graphics.beginFill(0x0A0A0A, 0.94);
                sp.graphics.lineStyle(1, 0x444444, 1.0);
                sp.graphics.drawRect(0, 0, w, h);
                sp.graphics.endFill();
                sp.addChild(tf);

                var tx:Number = stage.mouseX + 12;
                var ty:Number = stage.mouseY - h - 8;
                if (tx + w > stage.stageWidth - 8) tx = stage.stageWidth - w - 8;
                if (ty < 8) ty = stage.mouseY + 18;
                sp.x = Math.max(8, tx);
                sp.y = Math.max(8, ty);

                stage.addChild(sp);
                toast = sp;
                var now:int = getTimer();
                toastFadeStart = now + 650;
                toastUntil = now + 1050;
            } catch (err:Error) {}
        }

        private function updateToast():void {
            if (toast == null) return;
            var now:int = getTimer();
            if (now >= toastUntil) {
                if (toast.parent != null) toast.parent.removeChild(toast);
                toast = null;
                return;
            }
            if (now > toastFadeStart) {
                toast.alpha = Math.max(0, (toastUntil - now) / Number(toastUntil - toastFadeStart));
            }
        }
    }
}
