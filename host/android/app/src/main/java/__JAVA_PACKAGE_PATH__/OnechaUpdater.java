package __JAVA_PACKAGE__;

import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.net.Uri;
import android.os.Build;
import android.provider.Settings;
import android.util.Log;

import androidx.core.content.FileProvider;

import org.json.JSONObject;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.security.MessageDigest;
import java.util.concurrent.ExecutorService;

final class OnechaUpdater {
    static final int REQUEST_INSTALL_PERMISSION = 4108;
    private static final int MAX_BYTES = 512 * 1024 * 1024;
    private static final String APK_TYPE = "application/vnd.android.package-archive";

    private OnechaUpdater() {}

    static boolean needsPermission(Activity activity) {
        return Build.VERSION.SDK_INT >= 26 && !activity.getPackageManager().canRequestPackageInstalls();
    }

    static void requestPermission(Activity activity) {
        Intent intent = new Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                Uri.fromParts("package", activity.getPackageName(), null));
        activity.startActivityForResult(intent, REQUEST_INSTALL_PERMISSION);
    }

    static void start(Activity activity, ExecutorService worker, long sequence, String payload) {
        worker.execute(() -> {
            try {
                File apk = prepare(activity, new JSONObject(payload));
                activity.runOnUiThread(() -> {
                    try {
                        Uri uri = FileProvider.getUriForFile(activity, activity.getPackageName() + ".updates", apk);
                        Intent install = new Intent(Intent.ACTION_VIEW).setDataAndType(uri, APK_TYPE);
                        install.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
                        activity.startActivity(install);
                        OnechaNative.hostComplete(sequence, 0, "", null, 0);
                    } catch (RuntimeException error) {
                        fail(sequence, error);
                    }
                });
            } catch (Exception error) {
                fail(sequence, error);
            }
        });
    }

    private static void fail(long sequence, Exception error) {
        OnechaNative.hostComplete(sequence, 1, error.toString(), null, 0);
    }

    private static File prepare(Activity activity, JSONObject command) throws Exception {
        File dir = new File(activity.getCacheDir(), "updates");
        if (!dir.isDirectory() && !dir.mkdirs()) {
            throw new IOException("Could not create the update cache");
        }
        JSONObject apk = command.getJSONObject("apk");
        JSONObject patch = command.optJSONObject("patch");
        String version = command.getString("version");
        File installed = new File(activity.getApplicationInfo().sourceDir);
        File target = new File(dir, "onecha-" + version + ".apk");
        File[] previousFiles = dir.listFiles();
        if (previousFiles != null) {
            for (File file : previousFiles) {
                if (!file.equals(target)) file.delete();
            }
        }
        if (matches(target, apk)) return target;

        File staged = File.createTempFile("update-", ".apk", dir);
        try {
            if (patch == null || !tryPatch(installed, patch, command.getString("base_sha256"), apk, staged)) {
                download(apk, staged);
            }
            PackageInfo candidate = activity.getPackageManager().getPackageArchiveInfo(staged.getPath(), 0);
            PackageInfo current = activity.getPackageManager().getPackageInfo(activity.getPackageName(), 0);
            if (candidate == null || !current.packageName.equals(candidate.packageName)
                    || !version.equals(candidate.versionName) || versionCode(candidate) <= versionCode(current)) {
                throw new IOException("APK does not contain a newer Onecha version");
            }
            if (!staged.renameTo(target)) {
                throw new IOException("Could not save the verified update");
            }
            return target;
        } finally {
            staged.delete();
        }
    }

    private static long versionCode(PackageInfo info) {
        return Build.VERSION.SDK_INT >= 28 ? info.getLongVersionCode() : info.versionCode;
    }

    private static boolean tryPatch(File installed, JSONObject patch, String baseHash, JSONObject apk, File target) {
        try {
            if (!sha256(installed).equalsIgnoreCase(baseHash)) return false;
            File diff = File.createTempFile("diff-", ".tmp", target.getParentFile());
            try {
                download(patch, diff);
                return applyPatch(installed.getPath(), diff.getPath(), target.getPath(), apk.getLong("size"))
                        && matches(target, apk);
            } finally {
                diff.delete();
            }
        } catch (Exception error) {
            Log.w("OnechaUpdater", "Could not apply the differential update. Downloading the full APK.", error);
            return false;
        }
    }

    private static boolean matches(File file, JSONObject asset) throws Exception {
        return file.isFile() && file.length() == asset.getLong("size")
                && sha256(file).equalsIgnoreCase(asset.getString("sha256"));
    }

    private static String sha256(File file) throws Exception {
        try (InputStream input = new FileInputStream(file)) {
            return copyAndHash(input, null, file.length());
        }
    }

    private static void download(JSONObject asset, File target) throws Exception {
        long size = asset.getLong("size");
        URL url = new URL(asset.getString("url"));
        if (size <= 0 || size > MAX_BYTES || !"https".equals(url.getProtocol())) {
            throw new IOException("Invalid update download");
        }
        HttpURLConnection request = (HttpURLConnection) url.openConnection();
        request.setConnectTimeout(15000);
        request.setReadTimeout(30000);
        try {
            int status = request.getResponseCode();
            if (status != HttpURLConnection.HTTP_OK || !"https".equals(request.getURL().getProtocol())) {
                throw new IOException("Download returned HTTP " + status);
            }
            try (InputStream input = request.getInputStream(); FileOutputStream output = new FileOutputStream(target)) {
                if (!copyAndHash(input, output, size).equalsIgnoreCase(asset.getString("sha256"))) {
                    throw new IOException("Update checksum does not match");
                }
            }
        } finally {
            request.disconnect();
        }
    }

    private static String copyAndHash(InputStream input, FileOutputStream output, long size) throws Exception {
        MessageDigest hash = MessageDigest.getInstance("SHA-256");
        byte[] buffer = new byte[64 * 1024];
        long total = 0;
        int count;
        long deadline = android.os.SystemClock.elapsedRealtime() + 5 * 60 * 1000;
        while ((count = input.read(buffer)) != -1) {
            total += count;
            if (total > size || android.os.SystemClock.elapsedRealtime() > deadline) {
                throw new IOException("Update exceeded the size or time limit");
            }
            hash.update(buffer, 0, count);
            if (output != null) output.write(buffer, 0, count);
        }
        if (total != size) throw new IOException("Update size does not match");
        StringBuilder hex = new StringBuilder(64);
        for (byte value : hash.digest()) {
            hex.append(Character.forDigit((value & 0xff) >>> 4, 16));
            hex.append(Character.forDigit(value & 0xf, 16));
        }
        return hex.toString();
    }

    private static native boolean applyPatch(String installed, String patch, String target, long size);
}
