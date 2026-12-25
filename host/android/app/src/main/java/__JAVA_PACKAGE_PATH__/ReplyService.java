package __JAVA_PACKAGE__;

import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.os.IBinder;
import android.util.Log;

import androidx.core.app.NotificationCompat;
import androidx.core.app.ServiceCompat;
import androidx.core.content.ContextCompat;

/** Keeps in-flight transfers alive while the activity has stopped drawing. */
public final class ReplyService extends Service {
    private static final String CHANNEL = "replies";
    private static final String TOKEN = "token";

    static void start(Context context, long token) {
        Intent intent = new Intent(context, ReplyService.class).putExtra(TOKEN, token);
        try {
            ContextCompat.startForegroundService(context, intent);
        } catch (IllegalStateException | SecurityException e) {
            // Go can still consume replies for as long as the OS lets it run.
            Log.w("Oneach", "Background execution unavailable", e);
            ReplyNotifications.watch(context.getApplicationContext(), token, () -> {});
        }
    }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        long token = intent.getLongExtra(TOKEN, 0);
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
            .setOngoing(true)
            .setSilent(true);
        try {
            ServiceCompat.startForeground(this, 1, notification.build(),
                ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC);
        } catch (IllegalStateException | SecurityException e) {
            Log.w("Oneach", "Cannot promote reply service", e);
            ReplyNotifications.watch(getApplicationContext(), token, () -> {});
            stopSelf(startId);
            return START_NOT_STICKY;
        }
        // An earlier app switch must never stop a newer transfer.
        ReplyNotifications.watch(getApplicationContext(), token, () -> stopSelfResult(startId));
        return START_NOT_STICKY;
    }

    @Override public void onTimeout(int startId, int fgsType) {
        stopSelf();
    }

    @Override public IBinder onBind(Intent intent) { return null; }
}
