// Dawngate Reborn - Login Screen "Remember Password" Checkbox Widget.
//
// Injected cleanly into UI/Scaleform/LoginScreen/LoginScreen_BG.gfx (charID=2003, depth=2003).
// - Hides "New to Dawngate? Sign up now!" (signUpTextField) inside loginPanelMC.
// - Places a matching "Remember Password" checkbox in its exact spot directly below
//   "Remember Login Name".
// - Reads optional `remember_pw\t1\t<account>\t<base64(password)>` from LoginScreen/dgservers.json
//   (written by the Dawngate Reborn launcher from DPAPI-encrypted remember_pw.dat) and pre-fills
//   passwordInput (masked) with the box checked when a remembered password exists.
// - On login submit (capture phase priority 500, right after ServerPicker's priority 1000),
//   appends "~r" (checked) or "~n" (unchecked) to the login tag so front_blaze.go commits or
//   clears the remembered password ONLY after the server accepts the login.
package {
    import flash.display.DisplayObject;
    import flash.display.DisplayObjectContainer;
    import flash.display.Graphics;
    import flash.display.MovieClip;
    import flash.display.Sprite;
    import flash.events.Event;
    import flash.events.IOErrorEvent;
    import flash.events.MouseEvent;
    import flash.events.SecurityErrorEvent;
    import flash.net.URLLoader;
    import flash.net.URLRequest;
    import flash.text.TextField;
    import flash.text.TextFormat;
    import flash.utils.ByteArray;

    public class RememberPassword extends MovieClip {
        private static const B64:String = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

        private var b64Map:Object = null;
        private var hooked:Boolean = false;
        private var lp:DisplayObjectContainer = null;
        private var acc:Object = null;
        private var pw:Object = null;
        private var btn:Object = null;

        private var nativeCb:Object = null;
        private var cbSprite:Sprite = null;
        private var boxSprite:Sprite = null;
        private var labelTf:TextField = null;
        private var checked:Boolean = false;
        private var hovered:Boolean = false;
        private var userToggled:Boolean = false;

        private var savedEnabled:Boolean = false;
        private var savedAccount:String = "";
        private var savedPassword:String = "";
        private var listLoaded:Boolean = false;
        private var loading:Boolean = false;
        private var appliedThisShow:Boolean = false;
        private var userEditedPw:Boolean = false;
        private var wasVisible:Boolean = false;
        private var showFrames:int = 0;

        private var prevAcc:String = null;

        public function RememberPassword() {
            super();
            mouseEnabled = false;
            mouseChildren = true;
            buildB64Map();
            addEventListener(Event.ENTER_FRAME, onFrame, false, 0, false);
        }

        private function buildB64Map():void {
            b64Map = {};
            for (var i:int = 0; i < B64.length; i++) {
                b64Map[B64.charCodeAt(i)] = i;
            }
        }

        private function onFrame(e:Event):void {
            hideExpiredLinks();
            if (!hooked) {
                tryHook();
                return;
            }
            hideSignUp();

            var visNow:Boolean = (lp != null && lp.visible && lp.stage != null);
            if (visNow && !wasVisible) {
                appliedThisShow = false;
                userEditedPw = false;
                showFrames = 0;
                loadSavedState();
            }
            wasVisible = visNow;

            if (visNow) {
                showFrames++;
                if (!listLoaded && !loading && (showFrames % 20) == 0) {
                    loadSavedState();
                } else if (listLoaded && !savedEnabled && !loading && showFrames <= 150 && (showFrames % 30) == 0) {
                    loadSavedState();
                }
                if (listLoaded && !userEditedPw && showFrames <= 180) {
                    tryAutoFill();
                }
            }
        }

        private function tryHook():void {
            var r:Object = root;
            if (r == null) return;
            try {
                if (!("mcMaster" in r) || r["mcMaster"] == null) return;
                var master:Object = r["mcMaster"];
                if (!("loginPanelMC" in master) || master["loginPanelMC"] == null) return;
                lp = master["loginPanelMC"] as DisplayObjectContainer;
            } catch (err:Error) {
                lp = null;
            }
            if (lp == null) return;
            try {
                acc = ("accountInput" in lp) ? lp["accountInput"] : null;
                pw = ("passwordInput" in lp) ? lp["passwordInput"] : null;
                btn = ("btnLogin" in lp) ? lp["btnLogin"] : null;
            } catch (err2:Error) {}
            if (acc == null || pw == null || btn == null) return;

            hideSignUp();
            hideExpiredLinks();
            buildCheckbox();

            // Capture priority 500 runs strictly AFTER ServerPicker.foldBefore (1000) and BEFORE LoginScreen.OnLoginClicked
            lp.addEventListener("buttonClick", foldBefore, true, 500, false);
            lp.addEventListener("IF_Submit", foldBefore, true, 500, false);
            btn.addEventListener("buttonClick", restore, false, -500, false);
            acc.addEventListener("IF_Submit", restore, false, -500, false);
            pw.addEventListener("IF_Submit", restore, false, -500, false);
            if (pw is DisplayObject) {
                DisplayObject(pw).addEventListener(MouseEvent.MOUSE_DOWN, onUserTouchPw, true, 0, false);
                DisplayObject(pw).addEventListener("textInput", onUserTouchPw, true, 0, false);
            }

            hooked = true;
            wasVisible = (lp.visible && lp.stage != null);
            loadSavedState();
        }

        private function hideControl(obj:Object):void {
            if (obj == null) return;
            try {
                if (obj is DisplayObject) {
                    DisplayObject(obj).visible = false;
                }
                if ("mouseEnabled" in obj) obj["mouseEnabled"] = false;
                if ("mouseChildren" in obj) obj["mouseChildren"] = false;
                if ("enabled" in obj) obj["enabled"] = false;
                if ("tabEnabled" in obj) obj["tabEnabled"] = false;
            } catch (err:Error) {}
        }

        private function hideExpiredLinks():void {
            var r:Object = root;
            if (r != null) {
                try {
                    if ("mcLegal" in r && r["mcLegal"] != null) {
                        var legal:Object = r["mcLegal"];
                        hideControl(legal);
                        if ("TermsOfServiceMC" in legal) hideControl(legal["TermsOfServiceMC"]);
                        if ("PrivacyPolicyMC" in legal) hideControl(legal["PrivacyPolicyMC"]);
                    }
                } catch (errL:Error) {}
            }
            if (lp != null) {
                try {
                    if ("btnForgotPassword" in lp) {
                        hideControl(lp["btnForgotPassword"]);
                    }
                } catch (errF:Error) {}
            }
        }

        private function hideSignUp():void {
            if (lp == null) return;
            try {
                if ("signUpTextField" in lp && lp["signUpTextField"] != null) {
                    var su:Object = lp["signUpTextField"];
                    hideControl(su);
                    if ("text" in su && su["text"] != "") su["text"] = "";
                }
                if ("btnForgotPassword" in lp) {
                    hideControl(lp["btnForgotPassword"]);
                }
            } catch (err:Error) {}
        }

        private function buildCheckbox():void {
            if (nativeCb != null || cbSprite != null || lp == null) return;

            var cbX:Number = 36;
            var cbY:Number = 248;
            var fontName:String = "$Body";
            var fontSize:Object = 13;
            var textColor:uint = 0x99A6A6;
            var muteCb:DisplayObject = null;
            var remCb:DisplayObject = null;
            var suTf:DisplayObject = null;

            try {
                muteCb = ("muteMusicCheckbox" in lp) ? (lp["muteMusicCheckbox"] as DisplayObject) : null;
                remCb = ("rememberAcctCheckbox" in lp) ? (lp["rememberAcctCheckbox"] as DisplayObject) : null;
                suTf = ("signUpTextField" in lp) ? (lp["signUpTextField"] as DisplayObject) : null;

                if (remCb != null) {
                    cbX = remCb.x;
                    if (muteCb != null && (remCb.y - muteCb.y) > 10) {
                        cbY = remCb.y + (remCb.y - muteCb.y);
                    } else if (suTf != null) {
                        cbY = suTf.y;
                    } else {
                        cbY = remCb.y + 24;
                    }
                    // Preferred: instantiate the exact native CheckBox class used by rememberAcctCheckbox
                    var CbClass:Class = Object(remCb).constructor as Class;
                    if (CbClass != null) {
                        var inst:Object = new CbClass();
                        if (inst is DisplayObject) {
                            var ido:DisplayObject = DisplayObject(inst);
                            ido.x = cbX;
                            ido.y = cbY;
                            ido.scaleX = remCb.scaleX;
                            ido.scaleY = remCb.scaleY;
                            try {
                                if ("setSize" in inst && remCb.width > 10 && remCb.height > 10) {
                                    inst["setSize"](remCb.width, remCb.height);
                                }
                            } catch (szErr:Error) {}
                            try {
                                if ("autoSize" in remCb && "autoSize" in inst) inst["autoSize"] = remCb["autoSize"];
                                if ("soundMap" in remCb && "soundMap" in inst) inst["soundMap"] = remCb["soundMap"];
                                if ("focusable" in inst) inst["focusable"] = true;
                                if ("enabled" in inst) inst["enabled"] = true;
                                if ("toggle" in inst) inst["toggle"] = true;
                            } catch (propErr:Error) {}
                            inst["label"] = "Remember Password";
                            inst["selected"] = checked;
                            ido.addEventListener("select", onNativeToggle, false, 0, false);
                            ido.addEventListener("buttonClick", onNativeToggle, false, 0, false);
                            lp.addChild(ido);
                            nativeCb = inst;
                            return;
                        }
                    }
                    // Fallback font styling from native checkbox
                    if ("textField" in remCb && remCb["textField"] is TextField) {
                        var rtf:TextField = TextField(remCb["textField"]);
                        var rfmt:TextFormat = rtf.defaultTextFormat;
                        if (rfmt != null) {
                            if (rfmt.font != null && rfmt.font.length > 0) fontName = rfmt.font;
                            if (rfmt.size != null) fontSize = rfmt.size;
                            if (rfmt.color != null) textColor = uint(rfmt.color);
                        }
                    }
                } else if (suTf != null) {
                    cbX = suTf.x;
                    cbY = suTf.y;
                }
            } catch (err:Error) {}

            cbSprite = new Sprite();
            cbSprite.x = cbX;
            cbSprite.y = cbY;
            cbSprite.buttonMode = true;
            cbSprite.useHandCursor = true;
            cbSprite.mouseChildren = false;

            boxSprite = new Sprite();
            boxSprite.x = 0;
            boxSprite.y = 2;
            cbSprite.addChild(boxSprite);

            labelTf = new TextField();
            labelTf.x = 24;
            labelTf.y = 0;
            labelTf.width = 210;
            labelTf.height = 22;
            labelTf.selectable = false;
            labelTf.mouseEnabled = false;
            labelTf.embedFonts = true;
            var fmt:TextFormat = new TextFormat(fontName, fontSize, textColor, false);
            labelTf.defaultTextFormat = fmt;
            labelTf.text = "Remember Password";
            labelTf.setTextFormat(fmt);
            cbSprite.addChild(labelTf);

            var hit:Graphics = cbSprite.graphics;
            hit.beginFill(0x000000, 0.0);
            hit.drawRect(0, 0, 185, 22);
            hit.endFill();

            drawCheckbox();

            cbSprite.addEventListener(MouseEvent.CLICK, onToggleClick, false, 0, false);
            cbSprite.addEventListener(MouseEvent.ROLL_OVER, onHoverOver, false, 0, false);
            cbSprite.addEventListener(MouseEvent.ROLL_OUT, onHoverOut, false, 0, false);

            lp.addChild(cbSprite);
        }

        private function onUserTouchPw(e:Event):void {
            userEditedPw = true;
        }

        private function onNativeToggle(e:Event):void {
            if (nativeCb != null) {
                try {
                    checked = Boolean(nativeCb["selected"]);
                } catch (err:Error) {}
            }
            userToggled = true;
            if (!checked) {
                userEditedPw = true;
            }
        }

        private function setChecked(val:Boolean):void {
            checked = val;
            if (nativeCb != null) {
                try {
                    nativeCb["selected"] = val;
                } catch (err:Error) {}
            } else {
                drawCheckbox();
            }
        }

        private function drawCheckbox():void {
            if (boxSprite == null) return;
            var g:Graphics = boxSprite.graphics;
            g.clear();
            var borderCol:uint = hovered ? 0x8CC4C4 : 0x4E6464;
            var bgCol:uint = hovered ? 0x132224 : 0x0A1315;
            g.lineStyle(1, borderCol, 0.95);
            g.beginFill(bgCol, 0.96);
            g.drawRect(0, 0, 14, 14);
            g.endFill();

            // Inner subtle bevel
            g.lineStyle(1, 0x1D2E30, 0.7);
            g.drawRect(1, 1, 12, 12);

            if (checked) {
                // Crisp cyan-teal checkmark matching Dawngate's native checkboxes
                g.lineStyle(2.2, 0x5CE6E6, 1.0);
                g.moveTo(3, 7);
                g.lineTo(6, 10.5);
                g.lineTo(12, 2.5);
            }
        }

        private function onToggleClick(e:MouseEvent):void {
            e.stopImmediatePropagation();
            checked = !checked;
            userToggled = true;
            if (!checked) {
                userEditedPw = true;
            }
            drawCheckbox();
        }

        private function onHoverOver(e:MouseEvent):void {
            hovered = true;
            drawCheckbox();
        }

        private function onHoverOut(e:MouseEvent):void {
            hovered = false;
            drawCheckbox();
        }

        private function loadSavedState():void {
            if (loading) return;
            loading = true;
            try {
                var ldr:URLLoader = new URLLoader();
                ldr.addEventListener(Event.COMPLETE, function(ev:Event):void {
                    loading = false;
                    parseList(String(ldr.data));
                }, false, 0, false);
                ldr.addEventListener(IOErrorEvent.IO_ERROR, function(ev:Event):void {
                    loading = false;
                }, false, 0, false);
                ldr.addEventListener(SecurityErrorEvent.SECURITY_ERROR, function(ev:Event):void {
                    loading = false;
                }, false, 0, false);
                ldr.load(new URLRequest("LoginScreen/dgservers.json"));
            } catch (err:Error) {
                loading = false;
            }
        }

        private function parseList(txt:String):void {
            savedEnabled = false;
            savedAccount = "";
            savedPassword = "";
            if (txt != null) {
                var lines:Array = txt.replace(/\r/g, "").split("\n");
                for (var i:int = 0; i < lines.length; i++) {
                    var ln:String = String(lines[i]);
                    if (ln.indexOf("remember_pw\t") == 0) {
                        var parts:Array = ln.split("\t");
                        if (parts.length >= 4 && parts[1] == "1") {
                            var dec:String = b64DecodeUtf8(String(parts[3]));
                            if (dec != null && dec.length > 0) {
                                savedEnabled = true;
                                savedAccount = String(parts[2]).replace(/^\s+|\s+$/g, "");
                                savedPassword = dec;
                            }
                        }
                        break;
                    }
                }
            }
            listLoaded = true;
            if (!userToggled) {
                setChecked(savedEnabled);
            }
            tryAutoFill();
        }

        private function hasPwFocus():Boolean {
            if (stage == null || pw == null) return false;
            var f:DisplayObject = stage.focus;
            if (f == null) return false;
            var c:DisplayObjectContainer = pw as DisplayObjectContainer;
            return f == pw || (c != null && c.contains(f));
        }

        private function tryAutoFill():void {
            if (userEditedPw || !savedEnabled || savedPassword.length == 0) return;
            if (pw == null || acc == null) return;
            if (hasPwFocus()) return;
            try {
                var curPw:String = ("text" in pw && pw["text"] != null) ? String(pw["text"]) : "";
                if (curPw.length > 0) {
                    if (!userToggled && curPw == savedPassword) {
                        setChecked(true);
                    }
                    appliedThisShow = true;
                    return;
                }
                var curAcc:String = ("text" in acc && acc["text"] != null) ? String(acc["text"]) : "";
                // Strip any "#tag" or "#tag~r" suffix saved by Remember Login Name before comparing
                var baseAcc:String = curAcc;
                var hashIdx:int = baseAcc.indexOf("#");
                if (hashIdx >= 0) {
                    baseAcc = baseAcc.substr(0, hashIdx);
                }
                baseAcc = baseAcc.replace(/^\s+|\s+$/g, "");

                // Wait a few frames for FillSavedLoginCredentials to populate accountInput first
                if (baseAcc.length == 0 && showFrames < 10) return;

                if (savedAccount.length == 0 || baseAcc.length == 0 || baseAcc.toLowerCase() == savedAccount.toLowerCase()) {
                    if (baseAcc.length == 0 && savedAccount.length > 0) {
                        acc["text"] = savedAccount;
                    }
                    if ("displayAsPassword" in pw) {
                        pw["displayAsPassword"] = true;
                    }
                    pw["text"] = savedPassword;
                    if ("textField" in pw && pw["textField"] is TextField) {
                        TextField(pw["textField"]).displayAsPassword = true;
                    }
                    if (pw is DisplayObject) {
                        try {
                            DisplayObject(pw).dispatchEvent(new Event(Event.CHANGE, true));
                        } catch (ce:Error) {}
                    }
                    if (btn != null && "enabled" in btn) {
                        btn["enabled"] = true;
                    }
                    if (!userToggled) {
                        setChecked(true);
                    }
                    appliedThisShow = true;
                }
            } catch (err:Error) {}
        }

        private function foldBefore(e:Event):void {
            if (prevAcc != null || acc == null) return;
            if (e.target != btn && e.target != acc && e.target != pw) return;
            try {
                var cur:String = String(acc["text"]);
                if (cur.length == 0) return;
                // Do not touch ServerPicker's special add/remove commands (#+ / #-)
                if (cur.indexOf("#+") >= 0 || cur.indexOf("#-") >= 0) return;
                prevAcc = cur;
                var isChecked:Boolean = (nativeCb != null) ? Boolean(nativeCb["selected"]) : checked;
                var flag:String = isChecked ? "~r" : "~n";
                // Replace any stale ~r / ~n suffix with current checkbox state
                if (cur.length >= 2) {
                    var tail:String = cur.substr(cur.length - 2);
                    if (tail == "~r" || tail == "~n") {
                        cur = cur.substr(0, cur.length - 2);
                    }
                }
                if (cur.indexOf("#") >= 0) {
                    acc["text"] = cur + flag;
                } else {
                    acc["text"] = cur + "#" + flag;
                }
            } catch (err:Error) {}
        }

        private function restore(e:Event):void {
            if (prevAcc == null || acc == null) return;
            try {
                acc["text"] = prevAcc;
            } catch (err:Error) {}
            prevAcc = null;
        }

        private function b64DecodeUtf8(s:String):String {
            if (s == null) return "";
            // Trim trailing CR/LF/whitespace and '=' padding
            var clean:String = "";
            for (var k:int = 0; k < s.length; k++) {
                var cc:int = s.charCodeAt(k);
                if (cc > 32 && cc != 61) clean += s.charAt(k);
            }
            var n:int = clean.length;
            if (n == 0 || (n % 4) == 1) return "";
            var ba:ByteArray = new ByteArray();
            for (var i:int = 0; i < n; i += 4) {
                var c0:* = b64Map[clean.charCodeAt(i)];
                var c1:* = (i + 1 < n) ? b64Map[clean.charCodeAt(i + 1)] : null;
                if (c0 === undefined || c1 === undefined || c1 == null) return "";
                var v0:uint = uint(c0);
                var v1:uint = uint(c1);
                ba.writeByte(((v0 << 2) | (v1 >>> 4)) & 0xFF);
                if (i + 2 < n) {
                    var c2:* = b64Map[clean.charCodeAt(i + 2)];
                    if (c2 === undefined) return "";
                    var v2:uint = uint(c2);
                    ba.writeByte((((v1 & 0xF) << 4) | (v2 >>> 2)) & 0xFF);
                    if (i + 3 < n) {
                        var c3:* = b64Map[clean.charCodeAt(i + 3)];
                        if (c3 === undefined) return "";
                        var v3:uint = uint(c3);
                        ba.writeByte((((v2 & 0x3) << 6) | v3) & 0xFF);
                    }
                }
            }
            ba.position = 0;
            return ba.readUTFBytes(ba.length);
        }
    }
}
