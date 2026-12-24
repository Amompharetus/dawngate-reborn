// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 the OpenDawngateServer contributors.
//
// The mouse for buttons in a masked list. The client passes no click, and no pointer, to what lies under a mask (Flash
// does), so a list that scrolls behind one is dead. This sprite lies over the list, takes the mouse itself, finds the
// button at the point by its place, and hands it the events it listens to: click, doubleClick, rollOver and rollOut. The
// wheel's event goes on to the parent. A button is a Sprite with buttonMode on.
package opendawngate {
    import flash.display.DisplayObject;
    import flash.display.DisplayObjectContainer;
    import flash.display.Sprite;
    import flash.events.Event;
    import flash.events.MouseEvent;
    import flash.geom.Rectangle;
    import flash.utils.getTimer;

    public class MaskedClicks extends Sprite {
        private static const DOUBLE_MS:int = 400;

        private var list:DisplayObjectContainer;
        private var over:Sprite = null;
        private var last:Sprite = null; // clicked last, at lastAt
        private var lastAt:int = 0;

        public function MaskedClicks(list:DisplayObjectContainer, w:Number, h:Number) {
            this.list = list;
            graphics.beginFill(0, 0.01); // the client passes nothing to a fill it can't see
            graphics.drawRect(0, 0, w, h);
            graphics.endFill();
            addEventListener(MouseEvent.CLICK, onClick);
            addEventListener(MouseEvent.MOUSE_MOVE, onMove);
            addEventListener(MouseEvent.ROLL_OUT, onOut);
        }

        // the topmost button of c at a point of c
        private static function at(c:DisplayObjectContainer, x:Number, y:Number):Sprite {
            for (var i:int = c.numChildren - 1; i >= 0; i--) {
                var o:DisplayObject = c.getChildAt(i);
                var s:Sprite = o as Sprite;
                if (s == null || !s.visible) {
                    continue;
                }
                var px:Number = (x - s.x) / (s.scaleX || 1);
                var py:Number = (y - s.y) / (s.scaleY || 1);
                if (s.buttonMode) {
                    var b:Rectangle = s.getBounds(s);
                    if (px >= b.x && px < b.right && py >= b.y && py < b.bottom) {
                        return s;
                    }
                    continue;
                }
                s = at(s, px, py);
                if (s != null) {
                    return s;
                }
            }
            return null;
        }

        private function onClick(e:MouseEvent):void {
            if ("buttonIdx" in e && int(Object(e).buttonIdx) != 0) {
                return;
            }
            var s:Sprite = at(list, list.mouseX, list.mouseY);
            var now:int = getTimer();
            var twice:Boolean = s != null && s === last && now - lastAt < DOUBLE_MS;
            last = twice ? null : s;
            lastAt = now;
            if (s != null) {
                s.dispatchEvent(new MouseEvent(twice && s.doubleClickEnabled ? MouseEvent.DOUBLE_CLICK : MouseEvent.CLICK, false));
            }
        }

        private function onMove(e:Event):void {
            turn(at(list, list.mouseX, list.mouseY));
        }

        private function onOut(e:Event):void {
            turn(null);
        }

        private function turn(s:Sprite):void {
            if (s === over) {
                return;
            }
            var was:Sprite = over;
            over = s;
            buttonMode = s != null;
            if (was != null) {
                was.dispatchEvent(new MouseEvent(MouseEvent.ROLL_OUT, false));
            }
            if (s != null) {
                s.dispatchEvent(new MouseEvent(MouseEvent.ROLL_OVER, false));
            }
        }
    }
}
