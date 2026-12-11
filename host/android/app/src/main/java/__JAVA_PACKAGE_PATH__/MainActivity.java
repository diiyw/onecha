package __JAVA_PACKAGE__;

import android.app.Activity;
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

public final class MainActivity extends Activity {
    private OnixSurfaceView surfaceView;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
		super.onCreate(savedInstanceState);
		getWindow().clearFlags(WindowManager.LayoutParams.FLAG_FULLSCREEN);
		WindowCompat.setDecorFitsSystemWindows(getWindow(), false);
		getWindow().setSoftInputMode(Build.VERSION.SDK_INT >= 30
			? WindowManager.LayoutParams.SOFT_INPUT_ADJUST_NOTHING
			: WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);
		surfaceView = new OnixSurfaceView(this);
		FrameLayout rootView = new FrameLayout(this);
		rootView.setBackgroundColor(Color.BLACK);
		ViewCompat.setOnApplyWindowInsetsListener(rootView, (view, insets) -> {
			Insets safe = insets.getInsets(WindowInsetsCompat.Type.systemBars()
				| WindowInsetsCompat.Type.displayCutout());
			view.setPadding(safe.left, safe.top, safe.right, safe.bottom);
			// Keep the GPU surface at its safe-area size. Only the page reflows above the IME.
			int imeBottom = insets.getInsets(WindowInsetsCompat.Type.ime()).bottom;
			surfaceView.setKeyboardOverlap(Math.max(0, imeBottom - safe.bottom));
			return insets;
		});
		rootView.addView(surfaceView, new FrameLayout.LayoutParams(
			ViewGroup.LayoutParams.MATCH_PARENT,
			ViewGroup.LayoutParams.MATCH_PARENT
		));
		NativeBridge.initPlatformServices(rootView);
		OnechaHost.attach(this);
		setContentView(rootView);
		WindowInsetsControllerCompat bars = WindowCompat.getInsetsController(getWindow(), rootView);
		bars.setAppearanceLightStatusBars(false);
		bars.setAppearanceLightNavigationBars(false);
    }

    @Override
    protected void onResume() {
        super.onResume();
        surfaceView.onResume();
    }

    @Override
	protected void onPause() {
        surfaceView.onPause();
		super.onPause();
	}

	@Override
	protected void onActivityResult(int requestCode, int resultCode, android.content.Intent data) {
		if (!OnechaHost.onActivityResult(requestCode, resultCode, data)) {
			super.onActivityResult(requestCode, resultCode, data);
		}
	}

	@Override
	protected void onDestroy() {
		OnechaHost.detach();
		NativeBridge.shutdownPlatformServices();
		super.onDestroy();
	}

}
