package __JAVA_PACKAGE__;

import android.Manifest;
import android.app.Activity;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Build;
import android.util.Log;

import androidx.core.app.NotificationCompat;

final class ReplyNotifications {
    private static final String CHANNEL = "completed_replies";
    private static final String ASKED = "askedReplyNotifications";

    static void requestPermission(Activity activity) {
        if (Build.VERSION.SDK_INT < 33 || activity.checkSelfPermission(
                Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED) return;
        SharedPreferences prefs = activity.getSharedPreferences("oneach", Context.MODE_PRIVATE);
        if (prefs.getBoolean(ASKED, false)) return;
        prefs.edit().putBoolean(ASKED, true).apply();
        activity.requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 4110);
    }

    // Started once by the main looper. The listener holds no Activity and
    // sleeps in Go between events, including while the Surface is detached.
    private static boolean watching;

    static void watch(Context context, Runnable syncService) {
        if (watching) return;
        watching = true;
        Context app = context.getApplicationContext();
        new Thread(() -> {
            for (;;) {
                String id = OneachNative.nextReplyEvent();
                try {
                    if (!id.isEmpty()) post(app, id);
                } catch (RuntimeException e) {
                    Log.w("Oneach", "Reply notification unavailable", e);
                } finally {
                    syncService.run();
                }
            }
        }, "OneachReplies").start();
    }

    private static void post(Context context, String id) {
        if (Build.VERSION.SDK_INT >= 33 && context.checkSelfPermission(
                Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) return;
        NotificationManager manager = context.getSystemService(NotificationManager.class);
        if (!manager.areNotificationsEnabled()) return;
        if (Build.VERSION.SDK_INT >= 26) {
            manager.createNotificationChannel(new NotificationChannel(CHANNEL,
                context.getString(R.string.reply_done_channel), NotificationManager.IMPORTANCE_HIGH));
        }
        // Intent data makes the immutable tap target unique per conversation.
        Intent open = new Intent(context, MainActivity.class)
            .setData(new Uri.Builder().scheme("oneach").authority("reply").appendPath(id).build())
            .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP);
        PendingIntent tap = PendingIntent.getActivity(context, 0, open, PendingIntent.FLAG_IMMUTABLE);
        manager.notify(id, 2, new NotificationCompat.Builder(context, CHANNEL)
            .setSmallIcon(android.R.drawable.stat_notify_chat)
            .setContentTitle(context.getString(R.string.app_name))
            .setContentText(context.getString(R.string.reply_done))
            .setContentIntent(tap)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setDefaults(NotificationCompat.DEFAULT_ALL)
            .setAutoCancel(true)
            .build());
    }

    static void open(Intent intent) {
        Uri uri = intent.getData();
        if (uri != null && "oneach".equals(uri.getScheme()) && "reply".equals(uri.getAuthority())
                && uri.getPathSegments().size() == 1) {
            OneachNative.openReply(uri.getLastPathSegment());
        }
    }
}
