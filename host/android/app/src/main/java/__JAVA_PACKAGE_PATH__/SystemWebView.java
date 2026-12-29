package __JAVA_PACKAGE__;

import android.annotation.SuppressLint;
import android.graphics.Canvas;
import android.graphics.Path;
import android.graphics.Region;
import android.view.MotionEvent;
import android.view.ViewGroup;
import android.webkit.WebResourceError;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;

// Oneach only embeds the workspace preview. Unlike the general Onix host,
// it never installs a JavaScript interface accessible to untrusted frames.
final class SystemWebView implements AutoCloseable {
    // Values from Onix window/webview/backend_android.go.
    private static final int CREATE = 1, SET_HTML = 3, SET_BOUNDS = 5, SET_VISIBLE = 6, DESTROY = 7;
    private static final int VISIBLE = 1, HTML = 8, READY = 1, ERROR = 3;

    private final FrameLayout root;
    private final MainActivity activity;
    private WebView view;
    private PreviewLayer layer;
    private long currentID;

    SystemWebView(FrameLayout root) {
        this.root = root;
        activity = (MainActivity) root.getContext();
    }

    void sync() {
        for (long command; (command = NativeBridge.webViewCommand()) != 0; ) {
            long id = NativeBridge.webViewCommandID();
            try {
                dispatch((int) (command & 0xff), id);
            } catch (RuntimeException error) {
                NativeBridge.webViewEvent(id, ERROR, error.toString());
                if (id == currentID) close();
            } finally {
                NativeBridge.webViewCommandComplete(command >>> 8);
            }
        }
        if (layer != null) layer.syncMenu();
    }

    // The Onix surface is a sibling underneath this layer. Cut out just the
    // rounded menu, and let its scrim receive all pointer events until closed.
    private final class PreviewLayer extends FrameLayout {
        private final float[] rect = new float[5];
        private final Path hole = new Path();
        private boolean menuOpen;
        private float left, top, width, height, radius;

        PreviewLayer() { super(activity); }

        void syncMenu() {
            boolean open = OneachNative.webMenu(rect);
            if (open == menuOpen && (!open || (rect[0] == left && rect[1] == top &&
                    rect[2] == width && rect[3] == height && rect[4] == radius))) return;
            menuOpen = open;
            // Composite the browser as a texture so its hardware renderer
            // cannot bypass the parent's non-rectangular clip.
            view.setLayerType(open ? LAYER_TYPE_HARDWARE : LAYER_TYPE_NONE, null);
            setImportantForAccessibility(open ? IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS
                    : IMPORTANT_FOR_ACCESSIBILITY_AUTO);
            hole.reset();
            if (open) {
                left = rect[0]; top = rect[1]; width = rect[2]; height = rect[3]; radius = rect[4];
                hole.addRoundRect(left, top, left + width, top + height, radius, radius, Path.Direction.CW);
            }
            invalidate();
        }

        @Override protected void dispatchDraw(Canvas canvas) {
            if (!menuOpen) {
                super.dispatchDraw(canvas);
                return;
            }
            int save = canvas.save();
            if (android.os.Build.VERSION.SDK_INT >= 26) canvas.clipOutPath(hole);
            else canvas.clipPath(hole, Region.Op.DIFFERENCE);
            super.dispatchDraw(canvas);
            canvas.restoreToCount(save);
        }

        @Override public boolean dispatchTouchEvent(MotionEvent event) {
            return getAlpha() > 0 && !menuOpen && super.dispatchTouchEvent(event);
        }

        @Override public boolean dispatchGenericMotionEvent(MotionEvent event) {
            return getAlpha() > 0 && !menuOpen && super.dispatchGenericMotionEvent(event);
        }
    }

    private void dispatch(int command, long id) {
        if (command == CREATE) {
            if ((NativeBridge.webViewCommandFlags() & HTML) == 0) {
                throw new IllegalArgumentException("Only local HTML previews are supported");
            }
            close();
            currentID = id;
            create(id);
            resize();
            setVisible();
            load();
            return;
        }
        if (view == null || id != currentID) return;
        switch (command) {
            case SET_HTML: load(); break;
            case SET_BOUNDS: resize(); break;
            case SET_VISIBLE: setVisible(); break;
            case DESTROY: close(); break;
            default: throw new IllegalArgumentException("Unsupported preview command");
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private void create(long id) {
        view = new WebView(activity);
        WebSettings settings = view.getSettings();
        settings.setAllowFileAccess(false);
        settings.setAllowContentAccess(false);
        settings.setBlockNetworkLoads(true);
        settings.setJavaScriptEnabled(true);
        view.setWebViewClient(new WebViewClient() {
            @Override public boolean shouldOverrideUrlLoading(WebView source, WebResourceRequest request) {
                return !"about".equals(request.getUrl().getScheme());
            }

            @Override public void onPageFinished(WebView source, String url) {
                if (source != view || id != currentID) return;
                // onPageFinished alone does not guarantee the first frame is ready.
                source.postVisualStateCallback(id, new WebView.VisualStateCallback() {
                    @Override public void onComplete(long requestId) {
                        if (source == view && currentID == requestId) {
                            NativeBridge.webViewEvent(requestId, READY, "");
                        }
                    }
                });
            }

            @Override public void onReceivedError(WebView source, WebResourceRequest request, WebResourceError error) {
                if (source == view && request.isForMainFrame()) {
                    NativeBridge.webViewEvent(id, ERROR, error.getDescription().toString());
                }
            }
        });
        layer = new PreviewLayer();
        layer.addView(view, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        root.addView(layer, new FrameLayout.LayoutParams(0, 0));
    }

    private void load() {
        view.loadDataWithBaseURL("https://onix.invalid/", NativeBridge.webViewCommandText(), "text/html", "UTF-8", null);
    }

    private void resize() {
        FrameLayout.LayoutParams params = (FrameLayout.LayoutParams) layer.getLayoutParams();
        params.width = Math.max(0, Math.round(NativeBridge.webViewCommandWidth()));
        params.height = Math.max(0, Math.round(NativeBridge.webViewCommandHeight()));
        params.leftMargin = Math.round(NativeBridge.webViewCommandX());
        params.topMargin = Math.round(NativeBridge.webViewCommandY());
        layer.setLayoutParams(params);
    }

    private void setVisible() {
        boolean visible = (NativeBridge.webViewCommandFlags() & VISIBLE) != 0;
        // Keep the browser attached and measured while loading. The initial
        // alpha prevents a white frame without blocking visual state callbacks.
        layer.setAlpha(visible ? 1f : 0f);
        layer.setImportantForAccessibility(visible ? WebView.IMPORTANT_FOR_ACCESSIBILITY_AUTO
                : WebView.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS);
        if (!visible) view.clearFocus();
    }

    @Override public void close() {
        if (view == null) return;
        root.removeView(layer);
        layer.removeView(view);
        layer = null;
        view.destroy();
        view = null;
    }
}
