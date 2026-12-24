package {
    import flash.display.DisplayObject;
    import flash.display.DisplayObjectContainer;
    import flash.display.Loader;
    import flash.display.MovieClip;
    import flash.display.Sprite;
    import flash.events.Event;
    import flash.events.IOErrorEvent;
    import flash.events.SecurityErrorEvent;
    import flash.net.URLLoader;
    import flash.net.URLRequest;
    import flash.utils.getTimer;
    import flash.utils.setTimeout;

    /**
     * Rotates the Shaper on the login screen (LoginScreen_BG.gfx). A random Shaper comes first, then the next one fades
     * in every few seconds; each is shown once before any comes again.
     *
     * The game's own picture (the first child of the root: the landscape with Lillin) stays in the movie. Over it, inside
     * the same sprite, go the same landscape without Lillin and one Shaper at a time. Lillin's turn is the game's picture
     * itself. If the list or a picture can't be read, that picture is what the player sees, as before.
     *
     * The list is LoginScreen/dgshapers.json, plain lines with tabs, as the server list is:
     *     dawngate-shapers  1
     *     seconds           12
     *     shaper            Voluc       -> UI/Scaleform/LoginScreen/Shapers/Voluc.dds
     *     original          Lillin      -> the game's own picture
     *     end
     * At most two Shaper pictures are loaded at any time (both only while one fades into the other).
     */
    public class LoginShapers extends MovieClip {
        private static const LIST_URL:String = "LoginScreen/dgshapers.json";
        private static const LIST_MAGIC:String = "dawngate-shapers";
        private static const FOLDER:String = "LoginScreen/Shapers/";
        private static const LANDSCAPE:String = "Landscape";
        private static const ORIGINAL:String = "";      // the game's own picture, in the queue
        private static const W:int = 1366;
        private static const H:int = 768;
        private static const ART_X:int = 560;           // where a Shaper's picture goes, in the movie's own pixels
        private static const ART_SIZE:int = 800;
        private static const FADE_MS:int = 1400;
        private static const FIRST_FADE_MS:int = 700;
        private static const WAIT_MS:int = 4000;        // no picture by then: the game's own
        private static const SLIDE:int = 16;
        private static const MAX_FAILS:int = 3;

        private var background:DisplayObjectContainer = null;
        private var original:DisplayObject = null;
        private var layer:Sprite = null;
        private var landscape:Loader = null;
        private var landscapeReady:Boolean = false;
        private var names:Array = [];
        private var queue:Array = [];
        private var holdMs:int = 12000;
        private var current:Loader = null;              // null while the original shows
        private var currentName:String = null;
        private var next:Loader = null;
        private var nextName:String = null;
        private var nextReady:Boolean = false;
        private var fading:Boolean = false;
        private var shown:Boolean = false;              // the first picture is up
        private var since:int = 0;                      // when the fade or the wait began
        private var fails:int = 0;
        private var stopped:Boolean = false;

        public function LoginShapers() {
            super();
            mouseEnabled = false;
            mouseChildren = false;
            addEventListener(Event.ENTER_FRAME, onFrame);
        }

        private function onFrame(e:Event):void {
            if (background == null) {
                start();
                return;
            }
            if (stage == null || root == null || !root.visible) {
                return;
            }
            var now:int = getTimer();
            if (fading) {
                fade(now);
            } else if (!shown) {
                if (nextReady && (landscapeReady || nextName == ORIGINAL)) {
                    beginFade(now);
                } else if (now - since > WAIT_MS) {
                    giveUp();
                }
            } else if (now - since > holdMs) {
                if (nextReady && (landscapeReady || nextName == ORIGINAL)) {
                    beginFade(now);
                }
            }
        }

        private function start():void {
            var r:DisplayObjectContainer = root as DisplayObjectContainer;
            if (r == null || r.numChildren < 2) {
                return;
            }
            var bg:DisplayObjectContainer = r.getChildAt(0) as DisplayObjectContainer;
            if (bg == null || bg.numChildren < 1 || bg.width < W - 20) { // not the login screen this was made for
                stop_();
                return;
            }
            background = bg;
            original = bg.getChildAt(0);
            layer = new Sprite();
            layer.mouseEnabled = false;
            layer.mouseChildren = false;
            layer.graphics.beginFill(0x000000, 1);
            layer.graphics.drawRect(0, 0, W, H);
            layer.graphics.endFill();
            bg.addChild(layer);
            since = getTimer();
            loadList();
        }

        private function stop_():void {
            stopped = true;
            removeEventListener(Event.ENTER_FRAME, onFrame);
        }

        /** The game's own picture, for good. */
        private function giveUp():void {
            if (stopped) {
                return;
            }
            stop_();
            drop(next);
            drop(current);
            drop(landscape);
            next = current = landscape = null;
            if (layer != null && layer.parent != null) {
                layer.parent.removeChild(layer);
            }
        }

        // ---- the list ----

        private function loadList():void {
            var l:URLLoader = new URLLoader();
            l.addEventListener(Event.COMPLETE, function(e:Event):void {
                if (!stopped) {
                    readList(String(l.data));
                }
            });
            l.addEventListener(IOErrorEvent.IO_ERROR, onListError);
            l.addEventListener(SecurityErrorEvent.SECURITY_ERROR, onListError);
            try {
                l.load(new URLRequest(LIST_URL));
            } catch (err:Error) {
                giveUp();
            }
        }

        private function onListError(e:Event):void {
            giveUp();
        }

        private function readList(text:String):void {
            var lines:Array = text.replace(/\r/g, "").split("\n");
            if (String(lines[0]).split("\t")[0] != LIST_MAGIC) {
                giveUp();
                return;
            }
            for (var i:int = 1; i < lines.length; i++) {
                var f:Array = String(lines[i]).split("\t");
                if (f[0] == "end") {
                    break;
                } else if (f[0] == "seconds" && int(f[1]) >= 3) {
                    holdMs = int(f[1]) * 1000;
                } else if (f[0] == "shaper" && /^[A-Za-z0-9_]+$/.test(String(f[1]))) {
                    names.push(String(f[1]));
                } else if (f[0] == "original") {
                    names.push(ORIGINAL);
                }
            }
            if (names.length == 0) {
                giveUp();
                return;
            }
            landscape = load(LANDSCAPE, function():void {
                landscape.width = W;
                landscape.height = H;
                landscape.alpha = 0;
                layer.addChildAt(landscape, 0);
                landscapeReady = true;
            }, giveUp);
            loadNext();
        }

        /** Every Shaper once in a random order, then again; never the same one twice in a row. */
        private function draw():String {
            if (queue.length == 0) {
                queue = names.slice();
                for (var i:int = queue.length - 1; i > 0; i--) {
                    var j:int = int(Math.random() * (i + 1));
                    var t:String = queue[i];
                    queue[i] = queue[j];
                    queue[j] = t;
                }
                if (queue.length > 1 && queue[queue.length - 1] == currentName) {
                    queue.unshift(queue.pop());
                }
            }
            return queue.pop();
        }

        // ---- the pictures ----

        /** A texture the way the front end asks for one (img://), else beside the movie as the lists are. */
        private function load(name:String, done:Function, failed:Function):Loader {
            var ld:Loader = new Loader();
            var second:Boolean = false;
            var retry:Function = function(e:Event = null):void {
                if (stopped) {
                    return;
                }
                if (second) {
                    failed();
                    return;
                }
                second = true;
                try {
                    ld.load(new URLRequest(FOLDER + name + ".dds"));
                } catch (err:Error) {
                    setTimeout(failed, 1); // after the caller has its loader
                }
            };
            ld.contentLoaderInfo.addEventListener(Event.COMPLETE, function(e:Event):void {
                if (stopped) {
                    return;
                }
                if (ld.width < 1) {
                    retry();
                } else {
                    done();
                }
            });
            ld.contentLoaderInfo.addEventListener(IOErrorEvent.IO_ERROR, retry);
            ld.contentLoaderInfo.addEventListener(SecurityErrorEvent.SECURITY_ERROR, retry);
            try {
                ld.load(new URLRequest("img://UI/Scaleform/" + FOLDER + name + ".dds"));
            } catch (err:Error) {
                retry();
            }
            return ld;
        }

        private function loadNext():void {
            nextReady = false;
            nextName = draw();
            next = null;
            if (nextName == ORIGINAL) {
                nextReady = true;
                return;
            }
            next = load(nextName, function():void {
                fails = 0;
                next.width = ART_SIZE;
                next.height = ART_SIZE;
                next.y = 0;
                next.alpha = 0;
                nextReady = true;
            }, function():void {
                if (++fails >= MAX_FAILS) {
                    giveUp();
                } else {
                    loadNext();
                }
            });
        }

        private function drop(ld:Loader):void {
            if (ld == null) {
                return;
            }
            if (ld.parent != null) {
                ld.parent.removeChild(ld);
            }
            try {
                ld.unload();
            } catch (err:Error) {
            }
        }

        private function beginFade(now:int):void {
            fading = true;
            since = now;
            if (next != null) {
                layer.addChild(next);
            }
        }

        private static function ease(t:Number):Number {
            t = Math.max(0, Math.min(1, t));
            return t * t * (3 - 2 * t);
        }

        private function fade(now:int):void {
            var t:Number = Math.min(1, (now - since) / (shown ? FADE_MS : FIRST_FADE_MS));
            var s:Number = ease(t);
            // one Shaper leaves before the other is there: no two of them through each other
            var into:Number = shown && current != null ? ease((t - 0.4) / 0.6) : s;
            var toOriginal:Boolean = nextName == ORIGINAL;
            if (!shown) {
                if (toOriginal) {
                    layer.alpha = 1 - s;             // the black goes, the game's picture is under it
                } else {
                    landscape.alpha = s;
                }
            } else if (toOriginal) {
                layer.alpha = 1 - s;
            } else if (currentName == ORIGINAL) {
                landscape.alpha = 1;
                layer.alpha = s;
            }
            if (next != null) {
                next.alpha = shown && currentName == ORIGINAL ? 1 : into;
                next.x = ART_X + SLIDE * (1 - into);
            }
            if (current != null && !toOriginal) {
                current.alpha = 1 - ease(t / 0.55);
            }
            if (t < 1) {
                return;
            }
            fading = false;
            if (!shown) {
                layer.graphics.clear();          // the black is for the first moment only: later it would dim the fades
            }
            shown = true;
            since = now;
            drop(current);
            current = next;
            currentName = nextName;
            loadNext();
        }
    }
}
