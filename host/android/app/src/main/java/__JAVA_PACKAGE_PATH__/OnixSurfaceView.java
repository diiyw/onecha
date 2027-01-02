package __JAVA_PACKAGE__;

import android.app.Activity;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.graphics.Rect;
import android.os.Build;
import android.os.Bundle;
import android.os.LocaleList;
import android.text.Editable;
import android.text.InputType;
import android.text.Selection;
import android.text.SpannableStringBuilder;
import android.view.ActionMode;
import android.view.Choreographer;
import android.view.GestureDetector;
import android.view.KeyEvent;
import android.view.Menu;
import android.view.MenuItem;
import android.view.MotionEvent;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.view.View;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.inputmethod.BaseInputConnection;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.ExtractedText;
import android.view.inputmethod.ExtractedTextRequest;
import android.view.inputmethod.InputConnection;
import android.view.inputmethod.InputMethodManager;

import androidx.core.view.WindowInsetsControllerCompat;

import java.text.BreakIterator;
import java.util.Locale;

public final class OnixSurfaceView extends SurfaceView implements SurfaceHolder.Callback, Choreographer.FrameCallback {
    private static final long TEXT_INPUT_ACTIVE = 1L;
    private static final long TEXT_INPUT_MULTILINE = 1L << 1;
    private static final int TEXT_INPUT_KIND_DECIMAL = 1;
    private static final int TEXT_INPUT_KIND_INTEGER = 2;
    private static final int TEXT_COMMAND_BACKSPACE = 1;
    private static final int TEXT_COMMAND_ENTER = 2;

    private static final int TEXT_EDIT_PRESSED = 1;
    private static final int TEXT_EDIT_PASSWORD = 2;

    private final InputMethodManager inputMethodManager;
    private final ClipboardManager clipboard;
    private final GestureDetector textGestures;
    private ActionMode textEditMenu;
    private boolean started;
    private boolean surfaceReady;
    private boolean resumed;
    private boolean rendering;
    private boolean askedForNotifications;
    private final WindowInsetsControllerCompat systemBars;
    private boolean lightStatusBar;
    private int topInset;
    private int keyboardOverlap;
    private boolean insetsChanged;
    private boolean imageGesture;
    private long textInputConfig = Long.MIN_VALUE;
    private EditorConnection currentInputConnection;
    private final OnixMouseInput mouseInput = new OnixMouseInput();

    public OnixSurfaceView(Context context, WindowInsetsControllerCompat systemBars) {
        super(context);
        this.systemBars = systemBars;
        setFocusable(true);
        setFocusableInTouchMode(true);
        setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_YES);
        getHolder().addCallback(this);
        inputMethodManager = context.getSystemService(InputMethodManager.class);
        clipboard = context.getSystemService(ClipboardManager.class);
        textGestures = new GestureDetector(context, new GestureDetector.SimpleOnGestureListener() {
            @Override public boolean onDown(MotionEvent event) {
                return true;
            }

            @Override public void onLongPress(MotionEvent event) {
                showTextEditMenu((int)event.getX(), (int)event.getY());
            }
        });
    }

    private void showTextEditMenu(int x, int y) {
        final int flags = OneachNative.textEditFlags();
        final EditorConnection editor = currentInputConnection;
        if ((flags & TEXT_EDIT_PRESSED) == 0 || editor == null) {
            return;
        }
        finishTextEditMenu();
        editor.syncTextForMenu();
        if ((flags & TEXT_EDIT_PASSWORD) == 0) {
            editor.selectWord();
        }
        textEditMenu = startActionMode(new ActionMode.Callback2() {
            @Override public boolean onCreateActionMode(ActionMode mode, Menu menu) {
                if (!editor.password && editor.selectionStart() != editor.selectionEnd()) {
                    menu.add(0, android.R.id.cut, 0, android.R.string.cut);
                    menu.add(0, android.R.id.copy, 1, android.R.string.copy);
                }
                if (clipboard != null && clipboard.hasPrimaryClip()) {
                    menu.add(0, android.R.id.paste, 2, android.R.string.paste);
                }
                if (editor.getEditable().length() > 0 && !editor.password) {
                    menu.add(0, android.R.id.selectAll, 3, android.R.string.selectAll);
                }
                return menu.size() > 0;
            }

            @Override public boolean onPrepareActionMode(ActionMode mode, Menu menu) {
                return false;
            }

            @Override public boolean onActionItemClicked(ActionMode mode, MenuItem item) {
                final int id = item.getItemId();
                final boolean handled = editor.performContextMenuAction(id);
                if (id == android.R.id.selectAll && handled) {
                    if (mode.getMenu().findItem(android.R.id.copy) == null) {
                        mode.getMenu().add(0, android.R.id.cut, 0, android.R.string.cut);
                        mode.getMenu().add(0, android.R.id.copy, 1, android.R.string.copy);
                    }
                } else {
                    mode.finish();
                }
                return handled;
            }

            @Override public void onDestroyActionMode(ActionMode mode) {
                if (textEditMenu == mode) {
                    textEditMenu = null;
                }
            }

            @Override public void onGetContentRect(ActionMode mode, View view, Rect outRect) {
                outRect.set(x, y, x + 1, y + 1);
            }
        }, ActionMode.TYPE_FLOATING);
    }

    private void finishTextEditMenu() {
        if (textEditMenu != null) {
            textEditMenu.finish();
        }
    }

    @Override
    public void surfaceCreated(SurfaceHolder holder) {
        // Surface dimensions are delivered by surfaceChanged.
    }

    @Override
    public void surfaceChanged(SurfaceHolder holder, int format, int width, int height) {
        if (width <= 0 || height <= 0) {
            return;
        }
        NativeBridge.setDevicePixelRatio(resolveDevicePixelRatio(width, height));
        if (!surfaceReady) {
            NativeBridge.surfaceCreated(holder.getSurface(), width, height);
            surfaceReady = true;
        }
        if (!started) {
            NativeBridge.start(width, height);
            started = true;
        } else {
            NativeBridge.resize(width, height);
        }
        insetsChanged = true;
        syncFrameLoop();
    }

    @Override
    public void surfaceDestroyed(SurfaceHolder holder) {
        surfaceReady = false;
        syncFrameLoop();
        NativeBridge.surfaceDestroyed();
    }

    @Override
    public void doFrame(long frameTimeNanos) {
        if (!rendering) {
            return;
        }
        if (insetsChanged) {
            float height = Math.max(1, getHeight());
            OneachNative.setWindowInsets(Math.min(1f, topInset / height), Math.min(1f, keyboardOverlap / height));
            insetsChanged = false;
        }
        NativeBridge.update();
        int flags = OneachNative.frameFlags();
        ((MainActivity) getContext()).setWorkspaceBackEnabled((flags & OneachNative.WORKSPACE_BACK) != 0);
        boolean working = (flags & OneachNative.REPLY_WORKING) != 0;
        ReplyService.sync(getContext(), working);
        if (working && !askedForNotifications && getContext() instanceof Activity activity) {
            askedForNotifications = true;
            ReplyNotifications.requestPermission(activity);
        }
        boolean light = (flags & OneachNative.LIGHT_THEME) != 0;
        if (light != lightStatusBar) {
            systemBars.setAppearanceLightStatusBars(light);
            lightStatusBar = light;
        }
        OneachHost.sync();
        final long nextTextInputConfig = NativeBridge.textInputConfig();
        if (nextTextInputConfig != textInputConfig) {
            setTextInputConfig(nextTextInputConfig, NativeBridge.textInputValue());
        }
        if (currentInputConnection != null) {
            currentInputConnection.syncSelection();
        }
        Choreographer.getInstance().postFrameCallback(this);
    }

    void setWindowInsets(int top, int keyboard) {
        if (topInset == top && keyboardOverlap == keyboard) return;
        topInset = top;
        keyboardOverlap = keyboard;
        insetsChanged = true;
    }

    public void onResume() {
        resumed = true;
        syncFrameLoop();
    }

    public void onPause() {
        if (imageGesture) {
            OneachNative.imageTouch(false, -1, 0, 0, 0, 0);
            imageGesture = false;
        }
        finishTextEditMenu();
        mouseInput.release();
        resumed = false;
        syncFrameLoop();
    }

    // The surface can disappear before onPause or return after onResume.
    // A surface transition affects rendering and the CPU grant only.
    private void syncFrameLoop() {
        boolean ready = resumed && surfaceReady && started;
        if (rendering == ready) return;
        rendering = ready;
        if (ready) {
            ReplyService.setBackground(getContext(), false);
            Choreographer.getInstance().postFrameCallback(this);
        } else {
            Choreographer.getInstance().removeFrameCallback(this);
            ReplyService.setBackground(getContext(), true);
        }
    }

    float resolveDevicePixelRatio(int surfaceWidth, int surfaceHeight) {
        final int viewWidth = Math.max(getWidth(), 0);
        final int viewHeight = Math.max(getHeight(), 0);

        float ratio = 0f;
        if (viewWidth > 0) {
            ratio = (float) surfaceWidth / (float) viewWidth;
        }
        if (ratio <= 0f && viewHeight > 0) {
            ratio = (float) surfaceHeight / (float) viewHeight;
        }
        if (ratio <= 0f) {
            ratio = 1f;
        }
        return ratio;
    }

    @Override
    public boolean onTouchEvent(MotionEvent event) {
        if (mouseInput.handle(event)) {
            return true;
        }
        final int action = event.getActionMasked();
        if (action == MotionEvent.ACTION_DOWN) {
            finishTextEditMenu();
            imageGesture = OneachNative.imageTouch(true, 1, event.getX(), event.getY(), 0, 0);
            if (imageGesture) return true;
        } else if (imageGesture) {
            // ACTION_POINTER_UP still includes the lifted finger.
            int count = event.getPointerCount();
            int first = 0, second = 1;
            if (action == MotionEvent.ACTION_POINTER_UP) {
                count--;
                if (event.getActionIndex() == 0) first = 1;
                if (event.getActionIndex() <= 1) second = 2;
            } else if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) {
                count = action == MotionEvent.ACTION_UP ? 0 : -1;
                imageGesture = false;
            }
            OneachNative.imageTouch(false, count, event.getX(first), event.getY(first),
                    count > 1 ? event.getX(second) : 0, count > 1 ? event.getY(second) : 0);
            return true;
        }
        textGestures.onTouchEvent(event);
        final float x = event.getX();
        final float y = event.getY();

        switch (event.getActionMasked()) {
            case MotionEvent.ACTION_DOWN:
            case MotionEvent.ACTION_POINTER_DOWN:
                post(() -> NativeBridge.touchStart(x, y));
                return true;
            case MotionEvent.ACTION_MOVE:
                post(() -> NativeBridge.touchMove(x, y));
                return true;
            case MotionEvent.ACTION_UP:
            case MotionEvent.ACTION_POINTER_UP:
            case MotionEvent.ACTION_CANCEL:
                post(() -> NativeBridge.touchEnd(x, y));
                return true;
            default:
                return super.onTouchEvent(event);
        }
    }

    @Override
    public boolean onHoverEvent(MotionEvent event) {
        return mouseInput.handle(event) || super.onHoverEvent(event);
    }

    @Override
    public boolean onGenericMotionEvent(MotionEvent event) {
        return mouseInput.handle(event) || super.onGenericMotionEvent(event);
    }

    @Override
    public boolean onKeyDown(int keyCode, KeyEvent event) {
        if (textInputActive() && currentInputConnection != null) {
            // scrcpy delivers a desktop IME commit via the clipboard and KEYCODE_PASTE.
            if (keyCode == KeyEvent.KEYCODE_PASTE || (keyCode == KeyEvent.KEYCODE_V &&
                    (event.hasModifiers(KeyEvent.META_CTRL_ON) || event.hasModifiers(KeyEvent.META_META_ON)))) {
                if (event.getRepeatCount() == 0) {
                    currentInputConnection.performContextMenuAction(android.R.id.paste);
                }
                return true;
            }
            if (keyCode == KeyEvent.KEYCODE_DEL || keyCode == KeyEvent.KEYCODE_ENTER) {
                return currentInputConnection.sendKeyEvent(event);
            }
            int character = event.getUnicodeChar();
            if (!event.isCtrlPressed() && !event.isMetaPressed() &&
                    Character.isValidCodePoint(character) && !Character.isISOControl(character)) {
                return currentInputConnection.commitText(new String(Character.toChars(character)), 1);
            }
        }
        return super.onKeyDown(keyCode, event);
    }

    @Override
    public boolean onCheckIsTextEditor() {
        return textInputActive();
    }

    // Advertise insertion at the current selection without exposing field contents.
    @Override public void onInitializeAccessibilityNodeInfo(AccessibilityNodeInfo info) {
        super.onInitializeAccessibilityNodeInfo(info);
        if (textInputActive() && isFocused() && currentInputConnection != null) {
            info.setEditable(true);
            info.setPassword(currentInputConnection.password);
            info.getExtras().putInt("onrdp.action.COMMIT_TEXT", R.id.commit_text);
            info.addAction(new AccessibilityNodeInfo.AccessibilityAction(R.id.commit_text, null));
        }
    }

    @Override public boolean performAccessibilityAction(int action, Bundle arguments) {
        if (action != R.id.commit_text) {
            return super.performAccessibilityAction(action, arguments);
        }
        if (!resumed || !hasWindowFocus() || !isFocused() || !textInputActive()
                || currentInputConnection == null || arguments == null) {
            return false;
        }
        CharSequence text = arguments.getCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE);
        return text != null && text.length() > 0 && currentInputConnection.commitText(text, 1);
    }

    @Override
    public InputConnection onCreateInputConnection(EditorInfo outAttrs) {
        if (!textInputActive()) {
            return null;
        }
        if (currentInputConnection == null) {
            currentInputConnection = new EditorConnection(
                    textInputConfig, NativeBridge.textInputValue(),
                    (OneachNative.textEditFlags() & TEXT_EDIT_PASSWORD) != 0);
        }
        EditorConnection editor = currentInputConnection;
        final int kind = (int)((textInputConfig >> 2) & 0x3);
        outAttrs.imeOptions = EditorInfo.IME_FLAG_NO_EXTRACT_UI;
        if (editor.password) {
            outAttrs.inputType = InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD
                    | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS;
            // API keys use Latin letters, digits and punctuation.
            outAttrs.imeOptions |= EditorInfo.IME_FLAG_FORCE_ASCII;
            outAttrs.hintLocales = new LocaleList(Locale.ENGLISH);
        } else if (kind == TEXT_INPUT_KIND_DECIMAL || kind == TEXT_INPUT_KIND_INTEGER) {
            outAttrs.inputType = InputType.TYPE_CLASS_NUMBER | InputType.TYPE_NUMBER_FLAG_SIGNED;
            if (kind == TEXT_INPUT_KIND_DECIMAL) {
                outAttrs.inputType |= InputType.TYPE_NUMBER_FLAG_DECIMAL;
            }
        } else {
            outAttrs.inputType = InputType.TYPE_CLASS_TEXT;
            if (editor.multiline) {
                outAttrs.inputType |= InputType.TYPE_TEXT_FLAG_MULTI_LINE;
            }
        }
        outAttrs.imeOptions |= editor.multiline ? EditorInfo.IME_FLAG_NO_ENTER_ACTION : EditorInfo.IME_ACTION_DONE;
        outAttrs.initialSelStart = editor.selectionStart();
        outAttrs.initialSelEnd = editor.selectionEnd();
        if (Build.VERSION.SDK_INT >= 30) {
            outAttrs.setInitialSurroundingText(editor.getEditable());
        }
        return editor;
    }

    private void setTextInputConfig(long config, String initialValue) {
        finishTextEditMenu();
        textInputConfig = config;
        if (textInputActive()) {
            currentInputConnection = new EditorConnection(config, initialValue,
                    (OneachNative.textEditFlags() & TEXT_EDIT_PASSWORD) != 0);
            requestFocus();
            inputMethodManager.restartInput(this);
            inputMethodManager.showSoftInput(this, InputMethodManager.SHOW_IMPLICIT);
        } else {
            currentInputConnection = null;
            inputMethodManager.hideSoftInputFromWindow(getWindowToken(), 0);
            clearFocus();
            inputMethodManager.restartInput(this);
        }
    }

    private final class EditorConnection extends BaseInputConnection {
        private final long session;
        private final boolean multiline;
        private final boolean password;
        private final Editable text;
        private int reportedStart = -1;
        private int reportedEnd = -1;
        private int batchDepth;
        private String composing = "";

        EditorConnection(long session, String initialValue, boolean password) {
            super(OnixSurfaceView.this, true);
            this.session = session;
            this.multiline = (session & TEXT_INPUT_MULTILINE) != 0;
            this.password = password;
            text = new SpannableStringBuilder(initialValue == null ? "" : initialValue);
            syncSelection();
        }

        @Override public Editable getEditable() {
            return text;
        }

        @Override public boolean beginBatchEdit() {
            batchDepth++;
            return true;
        }

        @Override public boolean endBatchEdit() {
            if (batchDepth > 0) {
                batchDepth--;
            }
            return batchDepth > 0;
        }

        int selectionStart() {
            return Math.min(Selection.getSelectionStart(text), Selection.getSelectionEnd(text));
        }

        int selectionEnd() {
            return Math.max(Selection.getSelectionStart(text), Selection.getSelectionEnd(text));
        }

        void syncSelection() {
            final int start = utf16Offset(text, NativeBridge.textInputSelectionStart());
            final int end = utf16Offset(text, NativeBridge.textInputSelectionEnd());
            if (start != Selection.getSelectionStart(text) || end != Selection.getSelectionEnd(text)) {
                Selection.setSelection(text, start, end);
            }
            if (currentInputConnection == this && batchDepth == 0 && composing.isEmpty() &&
                    (start != reportedStart || end != reportedEnd)) {
                reportedStart = start;
                reportedEnd = end;
                inputMethodManager.updateSelection(OnixSurfaceView.this, start, end, -1, -1);
            }
        }

        void syncTextForMenu() {
            final String value = OneachNative.textEditValue();
            if (value != null && !value.contentEquals(text)) {
                text.replace(0, text.length(), value);
                syncSelection();
            }
        }

        @Override public boolean setSelection(int start, int end) {
            if (session != textInputConfig || start < 0 || end < 0 || start > text.length() || end > text.length()) {
                return false;
            }
            if (start != Selection.getSelectionStart(text) || end != Selection.getSelectionEnd(text)) {
                Selection.setSelection(text, start, end);
                NativeBridge.textSelection(session, Character.codePointCount(text, 0, start),
                        Character.codePointCount(text, 0, end));
            }
            return true;
        }

        @Override public ExtractedText getExtractedText(ExtractedTextRequest request, int flags) {
            if (password) {
                return null;
            }
            ExtractedText result = new ExtractedText();
            result.text = text.toString();
            result.selectionStart = selectionStart();
            result.selectionEnd = selectionEnd();
            result.partialStartOffset = -1;
            result.partialEndOffset = -1;
            result.flags = multiline ? 0 : ExtractedText.FLAG_SINGLE_LINE;
            return result;
        }

        @Override public boolean commitText(CharSequence value, int newCursorPosition) {
            if (session != textInputConfig) {
                return false;
            }
            finishComposition();
            if (value != null && value.length() > 0) {
                String rawValue = value.toString();
                if (isLineBreak(rawValue) && !multiline) {
                    NativeBridge.textCommand(session, TEXT_COMMAND_ENTER);
                } else {
                    insertText(rawValue);
                }
            }
            return true;
        }

        @Override public boolean setComposingText(CharSequence value, int newCursorPosition) {
            if (session != textInputConfig) {
                return false;
            }
            composing = value == null ? "" : value.toString();
            NativeBridge.textComposition(session, composing, !composing.isEmpty());
            return true;
        }

        @Override public boolean finishComposingText() {
            if (session != textInputConfig) {
                return false;
            }
            return commitText(composing, 1);
        }

        private void finishComposition() {
            if (!composing.isEmpty()) {
                composing = "";
                NativeBridge.textComposition(session, "", false);
            }
        }

        private void insertText(String rawValue) {
            final String value = sanitizeText(rawValue, multiline);
            if (value.isEmpty()) {
                return;
            }
            final int start = selectionStart();
            text.replace(start, selectionEnd(), value);
            Selection.setSelection(text, start + value.length());
            NativeBridge.textInput(session, value);
        }

        @Override public boolean deleteSurroundingText(int beforeLength, int afterLength) {
            return deleteAroundSelection(beforeLength, afterLength, false);
        }

        @Override public boolean deleteSurroundingTextInCodePoints(int beforeLength, int afterLength) {
            return deleteAroundSelection(beforeLength, afterLength, true);
        }

        private boolean deleteAroundSelection(int beforeLength, int afterLength, boolean codePoints) {
            if (session != textInputConfig || beforeLength < 0 || afterLength < 0) {
                return false;
            }
            if (!composing.isEmpty()) {
                if (beforeLength > 0) {
                    final int length = composing.length();
                    final int start;
                    if (codePoints) {
                        start = composing.offsetByCodePoints(length,
                                -Math.min(beforeLength, composing.codePointCount(0, length)));
                    } else {
                        int offset = Math.max(0, length - beforeLength);
                        if (offset > 0 && Character.isLowSurrogate(composing.charAt(offset))) {
                            offset--;
                        }
                        start = offset;
                    }
                    setComposingText(composing.substring(0, start), 1);
                }
                return true;
            }
            int start = selectionStart();
            int end = selectionEnd();
            if (start == end) {
                if (codePoints) {
                    start = Character.offsetByCodePoints(text, start,
                            -Math.min(beforeLength, Character.codePointCount(text, 0, start)));
                    end = Character.offsetByCodePoints(text, end,
                            Math.min(afterLength, Character.codePointCount(text, end, text.length())));
                } else {
                    start = Math.max(0, start - beforeLength);
                    end += Math.min(afterLength, text.length() - end);
                    if (start > 0 && start < text.length() && Character.isLowSurrogate(text.charAt(start))) {
                        start--;
                    }
                    if (end < text.length() && Character.isLowSurrogate(text.charAt(end))) {
                        end++;
                    }
                }
            }
            deleteRange(start, end);
            return true;
        }

        private void deleteRange(int start, int end) {
            if (start >= end) {
                return;
            }
            setSelection(start, end);
            text.delete(start, end);
            Selection.setSelection(text, start);
            NativeBridge.textCommand(session, TEXT_COMMAND_BACKSPACE);
        }

        @Override public boolean sendKeyEvent(KeyEvent event) {
            if (session != textInputConfig) {
                return false;
            }
            switch (event.getKeyCode()) {
                case KeyEvent.KEYCODE_DEL:
                    if (event.getAction() == KeyEvent.ACTION_DOWN) {
                        deleteSurroundingTextInCodePoints(1, 0);
                    }
                    return true;
                case KeyEvent.KEYCODE_ENTER:
                    if (event.getAction() == KeyEvent.ACTION_DOWN) {
                        emitEnter();
                    }
                    return true;
                default:
                    return super.sendKeyEvent(event);
            }
        }

        @Override public boolean performEditorAction(int actionCode) {
            if (session != textInputConfig) {
                return false;
            }
            emitEnter();
            return true;
        }

        private void emitEnter() {
            if (multiline) {
                commitText("\n", 1);
            } else {
                NativeBridge.textCommand(session, TEXT_COMMAND_ENTER);
            }
        }

        @Override public boolean performContextMenuAction(int id) {
            if (session != textInputConfig) {
                return false;
            }
            switch (id) {
                case android.R.id.selectAll:
                    return !password && setSelection(0, text.length());
                case android.R.id.cut:
                case android.R.id.copy:
                    if (password || clipboard == null || selectionStart() == selectionEnd()) {
                        return false;
                    }
                    clipboard.setPrimaryClip(ClipData.newPlainText("text",
                            text.subSequence(selectionStart(), selectionEnd()).toString()));
                    if (id == android.R.id.cut) {
                        finishComposition();
                        deleteRange(selectionStart(), selectionEnd());
                    }
                    return true;
                case android.R.id.paste:
                case android.R.id.pasteAsPlainText:
                    final ClipData clip = clipboard == null ? null : clipboard.getPrimaryClip();
                    if (clip == null || clip.getItemCount() == 0) {
                        return false;
                    }
                    final CharSequence value = clip.getItemAt(0).coerceToText(getContext());
                    if (value != null) {
                        finishComposition();
                        insertText(value.toString());
                    }
                    return true;
                default:
                    return false;
            }
        }

        void selectWord() {
            final int caret = selectionEnd();
            if (selectionStart() != caret || text.length() == 0) {
                return;
            }
            final BreakIterator words = BreakIterator.getWordInstance();
            words.setText(text.toString());
            final int end = words.following(caret);
            final int start = words.previous();
            final int wordEnd = end == BreakIterator.DONE ? text.length() : end;
            if (start >= 0 && start < wordEnd && !Character.isWhitespace(Character.codePointAt(text, start))) {
                setSelection(start, wordEnd);
            }
        }
    }

    private boolean textInputActive() {
        return (textInputConfig & TEXT_INPUT_ACTIVE) != 0;
    }

    private static boolean isLineBreak(String value) {
        for (int i = 0; i < value.length(); i++) {
            final char ch = value.charAt(i);
            if (ch != '\n' && ch != '\r') {
                return false;
            }
        }
        return !value.isEmpty();
    }

    private static int utf16Offset(CharSequence value, int codePoints) {
        return Character.offsetByCodePoints(value, 0,
                Math.max(0, Math.min(codePoints, Character.codePointCount(value, 0, value.length()))));
    }

    private static String sanitizeText(String value, boolean multiline) {
        final String normalized = value.replace("\r\n", "\n").replace('\r', '\n');
        final StringBuilder clean = new StringBuilder(normalized.length());
        for (int offset = 0; offset < normalized.length();) {
            final int codePoint = normalized.codePointAt(offset);
            offset += Character.charCount(codePoint);
            if (codePoint == '\n' || codePoint == '\t') {
                if (multiline) {
                    clean.appendCodePoint(codePoint);
                }
            } else if (!Character.isISOControl(codePoint)) {
                clean.appendCodePoint(codePoint);
            }
        }
        return clean.toString();
    }
}
