// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 the OpenDawngateServer contributors.
//
// Text work without regular expressions. The released client's RegExp gives wrong results: "<font ...>Life</font>" with
// its tags replaced by "" came out as "8R" + two boxes + "/font>", seen in the game. So no class of ours uses RegExp.
package opendawngate {
    public class Str {
        public static const DIGITS:String = "0123456789";
        public static const LETTERS:String = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ";

        // the characters of s that are in set
        public static function keep(s:String, set:String):String {
            var out:String = "";
            for (var i:int = 0; i < s.length; i++) {
                if (set.indexOf(s.charAt(i)) >= 0) {
                    out += s.charAt(i);
                }
            }
            return out;
        }

        // whether every character of s is in set, and there are min to max of them
        public static function only(s:String, set:String, min:int, max:int):Boolean {
            return s.length >= min && s.length <= max && keep(s, set).length == s.length;
        }

        // a by b, everywhere
        public static function swap(s:String, a:String, b:String):String {
            return s.split(a).join(b);
        }

        // without its <tags>; a "<" that is never closed stays
        public static function plain(s:String):String {
            var out:String = "", at:int = 0;
            while (true) {
                var a:int = s.indexOf("<", at);
                var b:int = a < 0 ? -1 : s.indexOf(">", a);
                if (b < 0) {
                    return out + s.substr(at);
                }
                out += s.substring(at, a);
                at = b + 1;
            }
            return out;
        }

        private static function blank(s:String, i:int):Boolean {
            var c:Number = s.charCodeAt(i);
            return c <= 32 || c == 160;
        }

        public static function trim(s:String):String {
            var a:int = 0, b:int = s.length;
            while (a < b && blank(s, a)) {
                a++;
            }
            while (b > a && blank(s, b - 1)) {
                b--;
            }
            return s.substring(a, b);
        }

        // on one line: line ends and tabs as spaces
        public static function line(s:String):String {
            return swap(swap(swap(s, "\r", " "), "\n", " "), "\t", " ");
        }

        // the words between blanks
        public static function words(s:String):Array {
            var out:Array = [];
            for each (var w:String in line(s).split(" ")) {
                if (w != "") {
                    out.push(w);
                }
            }
            return out;
        }

        // the lines of a file, whichever line ends it has
        public static function lines(s:String):Array {
            return swap(s, "\r", "").split("\n");
        }

        // the letters of s from i on, at most max
        public static function lettersAt(s:String, i:int, max:int):String {
            var a:int = i;
            while (i < s.length && i - a < max && LETTERS.indexOf(s.charAt(i)) >= 0) {
                i++;
            }
            return s.substring(a, i);
        }

        // the letters after a mark in s; "" without it
        public static function lettersAfter(s:String, mark:String):String {
            var i:int = s.indexOf(mark);
            return i < 0 ? "" : lettersAt(s, i + mark.length, 24);
        }
    }
}
