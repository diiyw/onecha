package __JAVA_PACKAGE__;

import android.app.Activity;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.graphics.Color;
import android.os.Build;
import android.os.Bundle;
import android.view.ViewGroup;
import android.view.WindowManager;
import android.widget.FrameLayout;

import androidx.core.graphics.Insets;
import androidx.core.view.ViewCompat;
import androidx.core.view.WindowCompat;
import androidx.core.view.WindowInsetsCompat;
import androidx.core.view.WindowInsetsControllerCompat;

import java.util.TimeZone;

public final class MainActivity extends Activity {
    private OnixSurfaceView surfaceView;
    private boolean workspaceHandlesBack;
    private android.window.OnBackInvokedCallback workspaceBackCallback;

    void setWorkspaceBackEnabled(boolean enabled) {
        if (enabled == workspaceHandlesBack) return;
        workspaceHandlesBack = enabled;
        if (Build.VERSION.SDK_INT >= 33) {
            if (enabled) {
                workspaceBackCallback = OneachNative::workspaceBack;
                getOnBackInvokedDispatcher().registerOnBackInvokedCallback(
                        android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT, workspaceBackCallback);
            } else {
                getOnBackInvokedDispatcher().unregisterOnBackInvokedCallback(workspaceBackCallback);
                workspaceBackCallback = null;
            }
        }
    }

    @Override public void onBackPressed() {
        if (workspaceHandlesBack) OneachNative.workspaceBack();
        else super.onBackPressed();
    }

    private final BroadcastReceiver timeZoneChanges = new BroadcastReceiver() {
        @Override public void onReceive(Context context, Intent intent) {
            syncTimeZone();
        }
    };

    private static void syncTimeZone() {
        TimeZone zone = TimeZone.getDefault();
        OneachNative.setTimeZone(zone.getID(), zone.getOffset(System.currentTimeMillis()) / 1000);
    }

    @Override
    protected void onCreate(Bundle savedInstanceState) {
		super.onCreate(savedInstanceState);
		WindowCompat.setDecorFitsSystemWindows(getWindow(), false);
		getWindow().setSoftInputMode(Build.VERSION.SDK_INT >= 30
			? WindowManager.LayoutParams.SOFT_INPUT_ADJUST_NOTHING
			: WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);
		FrameLayout rootView = new FrameLayout(this);
		rootView.setBackgroundColor(Color.BLACK);
		setContentView(rootView);
		WindowInsetsControllerCompat bars = WindowCompat.getInsetsController(getWindow(), rootView);
		bars.setAppearanceLightStatusBars(false);
		bars.setAppearanceLightNavigationBars(false);
		surfaceView = new OnixSurfaceView(this, bars);
		ViewCompat.setOnApplyWindowInsetsListener(rootView, (view, insets) -> {
			Insets safe = insets.getInsets(WindowInsetsCompat.Type.systemBars()
				| WindowInsetsCompat.Type.displayCutout());
			// Draw behind the status bar. Only the page content avoids the top inset and IME.
			view.setPadding(safe.left, 0, safe.right, safe.bottom);
			int imeBottom = insets.getInsets(WindowInsetsCompat.Type.ime()).bottom;
			surfaceView.setWindowInsets(safe.top, Math.max(0, imeBottom - safe.bottom));
			return insets;
		});
		rootView.addView(surfaceView, new FrameLayout.LayoutParams(
			ViewGroup.LayoutParams.MATCH_PARENT,
			ViewGroup.LayoutParams.MATCH_PARENT
		));
		NativeBridge.initPlatformServices(rootView);
		ReplyService.attach(this);
		OneachHost.attach(this);
        if (savedInstanceState == null) {
            ReplyNotifications.open(getIntent());
        }
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        ReplyNotifications.open(intent);
    }

    @Override
    protected void onResume() {
        super.onResume();
        registerReceiver(timeZoneChanges, new IntentFilter(Intent.ACTION_TIMEZONE_CHANGED));
        syncTimeZone();
        surfaceView.onResume();
    }

    @Override
	protected void onPause() {
        unregisterReceiver(timeZoneChanges);
        surfaceView.onPause();
		super.onPause();
	}

	@Override
	protected void onActivityResult(int requestCode, int resultCode, android.content.Intent data) {
		if (!OneachHost.onActivityResult(requestCode, resultCode, data)) {
			super.onActivityResult(requestCode, resultCode, data);
		}
	}

	@Override
	protected void onDestroy() {
		OneachHost.detach();
		NativeBridge.shutdownPlatformServices();
		super.onDestroy();
	}

}
