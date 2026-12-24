package com.hyw.moments;

import android.content.Context;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.util.AttributeSet;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.CompletionInfo;
import android.view.inputmethod.ExtractedText;
import android.view.inputmethod.ExtractedTextRequest;
import android.view.inputmethod.InputConnection;
import android.view.inputmethod.InputContentInfo;

import com.getcapacitor.CapacitorWebView;

/**
 * 长按退格连续删除（第三次尝试，这次在原生层做）。
 *
 * 前两版在网页层用 keydown/beforeinput 判定，全告失败。原因查清了：
 * 国产输入法（搜狗/百度/讯飞等）的删除不走 KeyEvent，而是直接调
 * InputConnection.deleteSurroundingText，网页层完全看不到「按住」这个手势；
 * 而这类输入法按住退格时只发一次删除，不像 Gboard 那样自带重复。
 * 于是网页层既收不到按键，也等不到重复 —— 无解。
 *
 * 原生层是唯一能看到 InputConnection 调用的地方：
 *
 *   · IME 每次删一个字 = 一次 deleteSurroundingText 调用，这里全能拦到；
 *   · 一次删除后 600ms 内没有第二次（既没有 IME 的重复，也没有新的输入），
 *     就认定用户还按着退格 → 我们接管，按原生输入法的手感自己重复删；
 *   · 只要出现任何相反证据就立刻停：
 *       - IME 又发了删除/输入（commitText / setComposingText）→ 用户在打字
 *       - 手指碰到屏幕（onTouchEvent）→ 已经松手
 *       - 输入框失焦 / 连接关闭
 *       - 单次会话最长 5 秒，防失控
 *
 * 误删边界：单击一下退格然后 600ms 内既不碰屏幕也不打字，会误触发连删。
 * 这是「输入法不提供松手信号」前提下无法两全的取舍 —— 实际使用里
 * 单击后紧接触摸/输入的概率极高，风险窗口很小。
 */
public class MomentsWebView extends CapacitorWebView {

    public MomentsWebView(Context context, AttributeSet attrs) {
        super(context, attrs);
    }

    @Override
    public InputConnection onCreateInputConnection(EditorInfo outAttrs) {
        InputConnection real = super.onCreateInputConnection(outAttrs);
        if (real == null) return null;
        return new RepeatDeleteConnection(real);
    }

    @Override
    public boolean onTouchEvent(MotionEvent event) {
        // 手指一碰到网页就视为「没在按退格」，立即停掉我们发起的连删
        RepeatDeleteConnection.stopAll();
        return super.onTouchEvent(event);
    }

    /** 包装真正的 InputConnection：转发一切，只在删除上做文章。 */
    static class RepeatDeleteConnection implements InputConnection {

        private static final Handler MAIN = new Handler(Looper.getMainLooper());

        /** 一次删除后等多久判定「用户还按着」（国产输入法单击-松手通常 <300ms） */
        private static final long ENGAGE_DELAY_MS = 600;
        /** 接管后第一删的间隔，之后逐级加速 */
        private static final long REPEAT_SLOW_MS = 130;
        private static final long REPEAT_FAST_MS = 45;
        /** 加速前的慢删次数 */
        private static final int SLOW_COUNT = 5;
        /** 单次连删会话上限，防收不到停止信号时无限删 */
        private static final long MAX_SESSION_MS = 5000;

        private static InputConnection real;
        private static Runnable engage;
        private static Runnable repeater;
        private static long sessionStart;
        private static int repeatCount;

        RepeatDeleteConnection(InputConnection target) {
            synchronized (MAIN) {
                real = target;
                stopAll();
            }
        }

        static void stopAll() {
            synchronized (MAIN) {
                if (engage != null) {
                    MAIN.removeCallbacks(engage);
                    engage = null;
                }
                if (repeater != null) {
                    MAIN.removeCallbacks(repeater);
                    repeater = null;
                }
            }
        }

        /** IME 又发了一次删除：交还节奏，重新等 600ms 再判定 */
        private static void rearm() {
            synchronized (MAIN) {
                if (repeater != null) {
                    MAIN.removeCallbacks(repeater);
                    repeater = null;
                }
                if (engage != null) {
                    MAIN.removeCallbacks(engage);
                }
                engage = () -> {
                    synchronized (MAIN) {
                        engage = null;
                        startRepeatLocked();
                    }
                };
                MAIN.postDelayed(engage, ENGAGE_DELAY_MS);
            }
        }

        private static void startRepeatLocked() {
            sessionStart = System.currentTimeMillis();
            repeatCount = 0;
            repeater = new Runnable() {
                @Override
                public void run() {
                    synchronized (MAIN) {
                        if (repeater == null || real == null) return;
                        if (System.currentTimeMillis() - sessionStart > MAX_SESSION_MS) {
                            repeater = null;
                            return;
                        }
                        InputConnection c = real;
                        repeatCount++;
                        // 删 1 个字符。删到头时 WebView 自己会忽略，无副作用
                        c.deleteSurroundingText(1, 0);
                        long delay = repeatCount < SLOW_COUNT ? REPEAT_SLOW_MS : REPEAT_FAST_MS;
                        MAIN.postDelayed(this, delay);
                    }
                }
            };
            MAIN.post(repeater);
        }

        // ---------- 拦截的三类事件 ----------

        @Override
        public boolean deleteSurroundingText(int beforeLength, int afterLength) {
            rearm();
            return real.deleteSurroundingText(beforeLength, afterLength);
        }

        @Override
        public boolean deleteSurroundingTextInCodePoints(int beforeLength, int afterLength) {
            rearm();
            return real.deleteSurroundingTextInCodePoints(beforeLength, afterLength);
        }

        @Override
        public boolean commitText(CharSequence text, int newCursorPosition) {
            // 用户在打字 → 不可能还按着退格
            stopAll();
            return real.commitText(text, newCursorPosition);
        }

        @Override
        public boolean setComposingText(CharSequence text, int newCursorPosition) {
            // 拼音/注音编辑（含拼字中途的删减）→ IME 自己在管理，不掺和
            stopAll();
            return real.setComposingText(text, newCursorPosition);
        }

        @Override
        public boolean finishComposingText() {
            stopAll();
            return real.finishComposingText();
        }

        @Override
        public void closeConnection() {
            stopAll();
            real.closeConnection();
        }

        // ---------- 其余纯转发 ----------

        @Override
        public CharSequence getTextBeforeCursor(int length, int flags) {
            return real.getTextBeforeCursor(length, flags);
        }

        @Override
        public CharSequence getTextAfterCursor(int length, int flags) {
            return real.getTextAfterCursor(length, flags);
        }

        @Override
        public CharSequence getSelectedText(int flags) {
            return real.getSelectedText(flags);
        }

        @Override
        public int getCursorCapsMode(int reqModes) {
            return real.getCursorCapsMode(reqModes);
        }

        @Override
        public ExtractedText getExtractedText(ExtractedTextRequest request, int flags) {
            return real.getExtractedText(request, flags);
        }

        @Override
        public boolean setComposingRegion(int start, int end) {
            return real.setComposingRegion(start, end);
        }

        @Override
        public boolean commitCorrection(android.view.inputmethod.CorrectionInfo correctionInfo) {
            return real.commitCorrection(correctionInfo);
        }

        @Override
        public boolean setSelection(int start, int end) {
            return real.setSelection(start, end);
        }

        @Override
        public boolean performEditorAction(int actionCode) {
            return real.performEditorAction(actionCode);
        }

        @Override
        public boolean performContextMenuAction(int id) {
            return real.performContextMenuAction(id);
        }

        @Override
        public boolean beginBatchEdit() {
            return real.beginBatchEdit();
        }

        @Override
        public boolean endBatchEdit() {
            return real.endBatchEdit();
        }

        @Override
        public boolean sendKeyEvent(KeyEvent event) {
            return real.sendKeyEvent(event);
        }

        @Override
        public boolean clearMetaKeyStates(int states) {
            return real.clearMetaKeyStates(states);
        }

        @Override
        public boolean reportFullscreenMode(boolean enabled) {
            return real.reportFullscreenMode(enabled);
        }

        @Override
        public boolean performPrivateCommand(String action, Bundle data) {
            return real.performPrivateCommand(action, data);
        }

        @Override
        public boolean requestCursorUpdates(int cursorUpdateMode) {
            return real.requestCursorUpdates(cursorUpdateMode);
        }

        @Override
        public boolean commitCompletion(CompletionInfo text) {
            return real.commitCompletion(text);
        }

        @Override
        public boolean commitContent(InputContentInfo inputContentInfo, int flags, Bundle opts) {
            // 用户往输入框塞图片等内容 → 在操作，停掉连删
            stopAll();
            return real.commitContent(inputContentInfo, flags, opts);
        }

        @Override
        public Handler getHandler() {
            return real.getHandler();
        }
    }
}
