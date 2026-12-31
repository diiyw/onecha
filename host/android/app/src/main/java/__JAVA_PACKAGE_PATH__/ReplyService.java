package __JAVA_PACKAGE__;

import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PowerManager;
import android.util.Log;

import androidx.core.app.NotificationCompat;
import androidx.core.app.ServiceCompat;
import androidx.core.content.ContextCompat;

/** One service per set of in-flight replies, across activity pauses and resumes. */
public final class ReplyService extends Service {
    private static final String CHANNEL = "replies";
    private static final long WAKE_TIMEOUT_MS = 5 * 60_000L;

    // The activity, frame callbacks and service share the main looper. Only
    // the notification reader blocks on Go, and posts its result back here.
    private static final Handler MAIN = new Handler(Looper.getMainLooper());
    private static ReplyService running;
    private static boolean starting;
    private static boolean working;
    private static boolean background;
    private PowerManager.WakeLock wakeLock;

    // Start on the send frame while the user is still in the activity.
    static void sync(Context context, boolean active) {
        if (working == active) return;
        working = active;
        if (active) {
            start(context);
        } else if (running != null) {
            running.finish();
        }
    }

    private static void start(Context context) {
        if (starting || running != null) return;
        try {
            ContextCompat.startForegroundService(context, new Intent(context, ReplyService.class));
            starting = true;
        } catch (IllegalStateException | SecurityException e) {
            Log.w("Oneach", "Background execution unavailable", e);
        }
    }

    static void attach(Context context) {
        Context app = context.getApplicationContext();
        ReplyNotifications.watch(app, () -> MAIN.post(() -> sync(app, isWorking())));
    }

    private static boolean isWorking() {
        return (OneachNative.frameFlags() & OneachNative.REPLY_WORKING) != 0;
    }

    static void setBackground(Context context, boolean paused) {
        background = paused;
        OneachNative.setBackground(paused);
        sync(context, isWorking());
        if (paused && working) start(context);
        if (running != null) {
            if (paused && working) running.acquireWakeLock();
            else running.releaseWakeLock();
        }
    }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        starting = false;
        if (Build.VERSION.SDK_INT >= 26) {
            getSystemService(NotificationManager.class).createNotificationChannel(
                new NotificationChannel(CHANNEL, getString(R.string.reply_channel),
                    NotificationManager.IMPORTANCE_LOW));
        }
        Intent open = new Intent(this, MainActivity.class)
            .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP);
        PendingIntent tap = PendingIntent.getActivity(this, 0, open, PendingIntent.FLAG_IMMUTABLE);
        NotificationCompat.Builder notification = new NotificationCompat.Builder(this, CHANNEL)
            .setSmallIcon(android.R.drawable.stat_notify_chat)
            .setContentTitle(getString(R.string.app_name))
            .setContentText(getString(R.string.reply_running))
            .setContentIntent(tap)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .setOngoing(true)
            .setSilent(true);
        try {
            ServiceCompat.startForeground(this, 1, notification.build(),
                ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC);
        } catch (IllegalStateException | SecurityException e) {
            Log.w("Oneach", "Cannot promote reply service", e);
            stopSelf(startId);
            return START_NOT_STICKY;
        }
        // Even a very short request must satisfy startForegroundService's
        // promotion contract before stopping a late service start.
        running = this;
        if (!working) finish();
        else if (background) acquireWakeLock();
        return START_NOT_STICKY;
    }

    // Bound every acquisition, including long tool rounds. Never renew an
    // abandoned service, a completed transfer or a request waiting on input.
    private final Runnable renewWakeLock = () -> {
        if (running == this && background && isWorking() && wakeLock != null) {
            wakeLock.acquire(WAKE_TIMEOUT_MS);
            scheduleRenewal();
        } else {
            releaseWakeLock();
        }
    };

    private void scheduleRenewal() {
        MAIN.postDelayed(renewWakeLock, WAKE_TIMEOUT_MS / 2);
    }

    private void acquireWakeLock() {
        if (wakeLock != null) return;
        try {
            wakeLock = getSystemService(PowerManager.class).newWakeLock(
                PowerManager.PARTIAL_WAKE_LOCK, "Oneach:ReplyService");
            wakeLock.setReferenceCounted(false);
            wakeLock.acquire(WAKE_TIMEOUT_MS);
            scheduleRenewal();
        } catch (SecurityException e) {
            wakeLock = null;
            Log.w("Oneach", "Cannot keep the CPU awake for replies", e);
        }
    }

    private void releaseWakeLock() {
        MAIN.removeCallbacks(renewWakeLock);
        if (wakeLock != null && wakeLock.isHeld()) wakeLock.release();
        wakeLock = null;
    }

    private void finish() {
        releaseWakeLock();
        if (running == this) running = null;
        stopSelf();
    }

    @Override public void onTimeout(int startId, int fgsType) {
        finish();
    }

    @Override public void onDestroy() {
        releaseWakeLock();
        if (running == this) running = null;
        super.onDestroy();
    }

    @Override public IBinder onBind(Intent intent) { return null; }
}
