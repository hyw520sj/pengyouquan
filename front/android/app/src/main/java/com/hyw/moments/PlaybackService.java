package com.hyw.moments;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.graphics.Color;
import android.os.Build;
import android.os.IBinder;

import androidx.core.app.NotificationCompat;
import androidx.core.content.ContextCompat;

/**
 * 播放保活前台服务（v34）。
 *
 * 为什么必须有它：
 *   网页里的音乐是 WebView 里的 <audio>，进程一旦被系统回收，声音立刻断。
 *   而 Android 只对「有前台服务」的进程网开一面 —— 没有前台服务，
 *   锁屏 / 切后台几分钟后就会进 App Standby、Doze 的冷冻名单，
 *   国产 ROM 更是直接把后台进程清掉。用户看到的就是
 *   「刚切出去还能唱，过一会儿就没了」。
 *
 * 这个服务本身不播任何东西（真正的播放还在 WebView 里），
 * 它只做一件事：给进程披一件"前台"的外衣，让系统别冻我们。
 * 通知栏挂一条低优先级通知，这也是前台服务必须的代价。
 *
 * 生命周期由网页侧控制：
 *   window.MomentNative.startPlaybackService()  —— 开始播放 / 后台续播
 *   window.MomentNative.stopPlaybackService()   —— 暂停 / 关闭播放
 */
public class PlaybackService extends Service {

    private static final String CHANNEL_ID = "mm_playback";
    private static final int NOTIFY_ID = 1001;

    /** 网页侧调用：起（或确认）保活服务 */
    public static void start(Context ctx) {
        try {
            Intent it = new Intent(ctx, PlaybackService.class);
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                ContextCompat.startForegroundService(ctx, it);
            } else {
                ctx.startService(it);
            }
        } catch (Exception e) {
            // 起不来也不能影响播放本身（网页侧的音频还是能响，只是后台可能被冻）
        }
    }

    /** 网页侧调用：停 */
    public static void stop(Context ctx) {
        try {
            ctx.stopService(new Intent(ctx, PlaybackService.class));
        } catch (Exception e) {
            // ignore
        }
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        ensureChannel();
        Notification n = buildNotification();
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                // Android 10+ 显式声明类型，Android 14 起不声明会直接抛异常
                startForeground(NOTIFY_ID, n,
                        android.content.pm.ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK);
            } else {
                startForeground(NOTIFY_ID, n);
            }
        } catch (Exception e) {
            stopSelf();
            return START_NOT_STICKY;
        }
        // 被系统杀掉后不要自动重启：重启了也没有播放器在放，只会留一条假通知
        return START_NOT_STICKY;
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    private void ensureChannel() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return;
        NotificationManager nm = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        if (nm == null || nm.getNotificationChannel(CHANNEL_ID) != null) return;
        NotificationChannel ch = new NotificationChannel(
                CHANNEL_ID, "音乐播放", NotificationManager.IMPORTANCE_LOW);
        ch.setDescription("朋友圈后台播放时保持进程存活");
        ch.setShowBadge(false);
        ch.setSound(null, null);
        ch.enableVibration(false);
        ch.setLockscreenVisibility(Notification.VISIBILITY_PUBLIC);
        nm.createNotificationChannel(ch);
    }

    private Notification buildNotification() {
        return new NotificationCompat.Builder(this, CHANNEL_ID)
                .setContentTitle("朋友圈")
                .setContentText("音乐正在后台播放")
                .setSmallIcon(R.mipmap.ic_launcher)
                .setPriority(NotificationCompat.PRIORITY_LOW)
                .setCategory(NotificationCompat.CATEGORY_TRANSPORT)
                .setOngoing(true)
                .setSilent(true)
                .setShowWhen(false)
                .setColor(Color.parseColor("#7CB342"))
                .build();
    }
}
