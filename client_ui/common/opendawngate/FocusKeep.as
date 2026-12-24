package opendawngate {
    import flash.display.DisplayObject;
    import flash.display.Stage;
    import flash.events.Event;
    import flash.events.FocusEvent;
    import flash.utils.getDefinitionByName;

    // The client dies when a script reads stage.focus while the focused object has been taken off the stage and its script
    // side is gone (read of null in the player's Stage.focus, seen at match starts: the menus go while a button of theirs
    // still has the focus). So the focused object is held here, and the focus is cleared once it has left the stage.
    public class FocusKeep {
        private static const STAGE_CLASS:String = "com.gravity.framework.Gravity";
        private static var stage:Stage = null;
        private static var held:DisplayObject = null;

        // each frame, from a class of the front end's movie; costs two comparisons
        public static function frame():void {
            if (stage == null) {
                try {
                    stage = getDefinitionByName(STAGE_CLASS)["stage"] as Stage;
                } catch (err:Error) {
                }
                if (stage != null) {
                    stage.addEventListener(FocusEvent.FOCUS_IN, onFocus, true, 0, false);
                    stage.addEventListener(FocusEvent.FOCUS_IN, onFocus, false, 0, false);
                }
                return;
            }
            if (held != null && held.stage == null) {
                held = null;
                try {
                    stage.focus = null;
                } catch (err:Error) {
                }
            }
        }

        private static function onFocus(e:Event):void {
            held = e.target as DisplayObject;
        }
    }
}
