package __JAVA_PACKAGE__;

import android.app.Activity;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.ContentResolver;
import android.content.ContentValues;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.ImageDecoder;
import android.provider.MediaStore;
import android.os.Build;
import android.net.Uri;
import android.provider.OpenableColumns;
import android.provider.DocumentsContract;
import java.io.File;
import java.io.FileInputStream;
import java.io.OutputStream;
import android.util.Base64;
import android.webkit.MimeTypeMap;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;

/**
 * OneachHost polls commands queued by the Go runtime and answers them. Go never
 * calls into JNI, so every call here is a plain poll from the UI thread.
 */
public final class OneachHost {
	private static final int KIND_PICK_IMAGE = 1;
	private static final int KIND_PICK_FILE = 2;
	private static final int KIND_SECRET_GET = 3;
	private static final int KIND_SECRET_SET = 4;
	private static final int KIND_SECRET_DELETE = 5;
	private static final int KIND_FILES_DIR = 6;
	private static final int KIND_INSTALL_UPDATE = 7;
	private static final int KIND_COPY_TEXT = 9;

	private static final int KIND_OPEN_WORKSPACE = 10;
	private static final int KIND_EXPORT_FILE = 11;
	private static final int KIND_SAVE_DOWNLOAD = 12;
	private static final int KIND_NOTIFICATION_PERMISSION = 13;
	private static final int KIND_OPEN_WEB_URL = 14;
	private static final int REQUEST_EXPORT = 4109;
	private static File exportFile;

	private static final int REQUEST_PICK = 4107;
	private static final int MAX_PICK_BYTES = 16 * 1024 * 1024;
	private static final String KEY_ALIAS = "oneach.secrets";
	private static final String SECRET_PREFIX = "oneach.secret.";

	private static Activity activity;
	private static final ExecutorService worker = Executors.newSingleThreadExecutor();
	private static long handledSequence = 0;
	private static long pendingSequence = 0;
	private static boolean busy = false;
	private static boolean chatPick;
	private static String updatePayload;

	private OneachHost() {}

	public static void attach(Activity host) {
		activity = host;
	}

	public static void detach() {
		activity = null;
	}

	/** Polls one pending Go command and starts it. Called once per frame. */
	public static void sync() {
		if (busy) return;
		long packed = OneachNative.hostCommand();
		long sequence = packed >>> 8;
		if (sequence == 0 || sequence == handledSequence) return;
		handledSequence = sequence;
		pendingSequence = sequence;
		int kind = (int) (packed & 0xffL);
		switch (kind) {
			case KIND_FILES_DIR:
				OneachNative.hostComplete(sequence, 0, activity.getFilesDir().getAbsolutePath(), null, 0);
				break;
			case KIND_OPEN_WORKSPACE:
			case KIND_EXPORT_FILE:
			case KIND_SAVE_DOWNLOAD:
				workspace(sequence, kind);
				break;
			case KIND_PICK_IMAGE:
				startPick("image/*");
				break;
			case KIND_PICK_FILE:
				startPick("*/*");
				break;
			case KIND_SECRET_GET:
				secret(sequence, kind, OneachNative.hostCommandText());
				break;
			case KIND_SECRET_SET:
				secret(sequence, kind, OneachNative.hostCommandText());
				break;
			case KIND_SECRET_DELETE:
				secret(sequence, kind, OneachNative.hostCommandText());
				break;
			case KIND_INSTALL_UPDATE:
				startUpdate(sequence, OneachNative.hostCommandText());
				break;
			case KIND_OPEN_WEB_URL:
				openWebURL(sequence, OneachNative.hostCommandText());
				break;
			case KIND_NOTIFICATION_PERMISSION:
				ReplyNotifications.requestPermission(activity);
				OneachNative.hostComplete(sequence, 0, "", null, 0);
				break;
			case KIND_COPY_TEXT:
				copyText(sequence);
				break;
			default:
				OneachNative.hostComplete(sequence, 1, "unknown host command", null, 0);
				break;
		}
	}

	private static void openWebURL(long sequence, String target) {
		try {
			Uri uri = Uri.parse(target).normalizeScheme();
			if (!("http".equals(uri.getScheme()) || "https".equals(uri.getScheme()))
					|| uri.getHost() == null || uri.getHost().isEmpty()) {
				throw new IllegalArgumentException("Invalid web URL");
			}
			activity.startActivity(new Intent(Intent.ACTION_VIEW, uri).addCategory(Intent.CATEGORY_BROWSABLE));
			OneachNative.hostComplete(sequence, 0, "", null, 0);
		} catch (RuntimeException error) {
			OneachNative.hostComplete(sequence, 1, error.toString(), null, 0);
		}
	}

	private static void workspace(long sequence, int kind) {
		try {
			String path = new String(Base64.decode(OneachNative.hostCommandText(), Base64.DEFAULT), StandardCharsets.UTF_8);
			if (kind == KIND_OPEN_WORKSPACE) {
				Uri uri = WorkspaceProvider.directoryUri(activity, path);
				Intent view = new Intent(Intent.ACTION_VIEW)
					.setDataAndType(uri, DocumentsContract.Document.MIME_TYPE_DIR)
					.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION);
				try {
					activity.startActivity(view);
				} catch (android.content.ActivityNotFoundException e) {
					Intent browse = new Intent(Intent.ACTION_OPEN_DOCUMENT_TREE);
					browse.putExtra(DocumentsContract.EXTRA_INITIAL_URI, uri);
					activity.startActivity(browse);
				}
				OneachNative.hostComplete(sequence, 0, "", null, 0);
				return;
			}
			if (kind == KIND_SAVE_DOWNLOAD && Build.VERSION.SDK_INT >= 29) {
				ContentResolver resolver = activity.getContentResolver();
				worker.execute(() -> saveDownload(sequence, resolver, new File(path)));
				return;
			}
			exportFile = new File(path);
			Intent save = new Intent(Intent.ACTION_CREATE_DOCUMENT);
			save.addCategory(Intent.CATEGORY_OPENABLE);
			save.setType(WorkspaceProvider.mime(exportFile.getName()));
			save.putExtra(Intent.EXTRA_TITLE, exportFile.getName());
			busy = true;
			activity.startActivityForResult(save, REQUEST_EXPORT);
		} catch (RuntimeException error) {
			busy = false;
			exportFile = null;
			OneachNative.hostComplete(sequence, 1, error.toString(), null, 0);
		}
	}

	private static void writeExport(ContentResolver resolver, File source, Uri uri) throws java.io.IOException {
		try (FileInputStream in = new FileInputStream(source);
		     OutputStream out = resolver.openOutputStream(uri, "wt")) {
			if (out == null) throw new java.io.IOException("Cannot open destination");
			byte[] buffer = new byte[65536];
			int n;
			while ((n = in.read(buffer)) != -1) out.write(buffer, 0, n);
		}
	}

	@android.annotation.TargetApi(29)
	private static void saveDownload(long sequence, ContentResolver resolver, File source) {
		Uri uri = null;
		try {
			ContentValues values = new ContentValues();
			values.put(MediaStore.MediaColumns.DISPLAY_NAME, source.getName());
			values.put(MediaStore.MediaColumns.MIME_TYPE, WorkspaceProvider.mime(source.getName()));
			values.put(MediaStore.MediaColumns.RELATIVE_PATH, "Download/Oneach");
			values.put(MediaStore.MediaColumns.IS_PENDING, 1);
			uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values);
			if (uri == null) throw new java.io.IOException("Cannot create download");
			writeExport(resolver, source, uri);
			values.clear();
			values.put(MediaStore.MediaColumns.IS_PENDING, 0);
			if (resolver.update(uri, values, null, null) != 1) throw new java.io.IOException("Cannot publish download");
			OneachNative.hostComplete(sequence, 0, "Download/Oneach/" + displayName(uri), null, 0);
		} catch (Exception error) {
			if (uri != null) {
				try { resolver.delete(uri, null, null); } catch (RuntimeException ignored) {}
			}
			OneachNative.hostComplete(sequence, 1, error.toString(), null, 0);
		}
	}

	private static void copyText(long sequence) {
		try {
			ClipboardManager clipboard = activity.getSystemService(ClipboardManager.class);
			byte[] bytes = Base64.decode(OneachNative.hostCommandText(), Base64.DEFAULT);
			clipboard.setPrimaryClip(ClipData.newPlainText("Oneach", new String(bytes, StandardCharsets.UTF_8)));
			OneachNative.hostComplete(sequence, 0, "", null, 0);
		} catch (RuntimeException error) {
			OneachNative.hostComplete(sequence, 1, error.toString(), null, 0);
		}
	}

	private static void startUpdate(long sequence, String payload) {
		if (OneachUpdater.needsPermission(activity)) {
			updatePayload = payload;
			busy = true;
			try {
				OneachUpdater.requestPermission(activity);
			} catch (RuntimeException error) {
				updatePayload = null;
				busy = false;
				OneachNative.hostComplete(sequence, 1, error.toString(), null, 0);
			}
			return;
		}
		OneachUpdater.start(activity, worker, sequence, payload);
	}

	private static void startPick(String type) {
		chatPick = "chat".equals(OneachNative.hostCommandText());
		if (activity == null) {
			OneachNative.hostComplete(pendingSequence, 1, "host activity is unavailable", null, 0);
			return;
		}
		busy = true;
		Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT);
		intent.addCategory(Intent.CATEGORY_OPENABLE);
		intent.setType(type);
		intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, false);
		try {
			activity.startActivityForResult(intent, REQUEST_PICK);
		} catch (RuntimeException error) {
			busy = false;
			OneachNative.hostComplete(pendingSequence, 1, String.valueOf(error), null, 0);
		}
	}

	/** Delivers the picker result. Called from MainActivity.onActivityResult. */
	public static boolean onActivityResult(int requestCode, int resultCode, Intent data) {
		if (requestCode == OneachUpdater.REQUEST_INSTALL_PERMISSION) {
			String payload = updatePayload;
			updatePayload = null;
			busy = false;
			if (payload != null && !OneachUpdater.needsPermission(activity)) {
				OneachUpdater.start(activity, worker, pendingSequence, payload);
			} else if (payload != null) {
				OneachNative.hostComplete(pendingSequence, 1, activity.getString(R.string.update_permission_required), null, 0);
			}
			return true;
		}
		if (requestCode != REQUEST_PICK && requestCode != REQUEST_EXPORT) return false;
		final File source = exportFile;
		exportFile = null;
		busy = false;
		final long sequence = pendingSequence;
		if (resultCode != Activity.RESULT_OK || data == null || data.getData() == null) {
			OneachNative.hostComplete(sequence, 1, "cancelled", null, 0);
			return true;
		}
		final Uri uri = data.getData();
		if (requestCode == REQUEST_EXPORT) {
			if (source == null) return true;
			final ContentResolver resolver = activity.getContentResolver();
			worker.execute(() -> {
				try {
					writeExport(resolver, source, uri);
					OneachNative.hostComplete(sequence, 0, "", null, 0);
				} catch (Exception e) {
					OneachNative.hostComplete(sequence, 1, e.toString(), null, 0);
				}
			});
			return true;
		}
		final boolean forChat = chatPick;
		worker.execute(() -> {
			try {
				byte[] bytes = read(uri);
				if (forChat) bytes = chatImage(bytes);
				OneachNative.hostComplete(sequence, 0, displayName(uri), bytes, bytes.length);
			} catch (Exception error) {
				OneachNative.hostComplete(sequence, 1, String.valueOf(error), null, 0);
			}
		});
		return true;
	}

	// Let the platform decode HEIF, AVIF and other installed bitmap formats.
	// Leave ordinary files and formats handled directly by Go intact.
	private static byte[] chatImage(byte[] data) {
		BitmapFactory.Options options = new BitmapFactory.Options();
		options.inJustDecodeBounds = true;
		BitmapFactory.decodeByteArray(data, 0, data.length, options);
		String type = options.outMimeType;
		if (type == null && Build.VERSION.SDK_INT < 28) return data;
		if (("image/jpeg".equals(type) || "image/png".equals(type) ||
				"image/webp".equals(type) || "image/gif".equals(type)) &&
				(long) options.outWidth * options.outHeight <= 24000000) return data;
		Bitmap bitmap = null;
		try {
			if (Build.VERSION.SDK_INT >= 28) {
				bitmap = decodeChatImage(data);
			} else {
				options.inJustDecodeBounds = false;
				int side = Math.max(options.outWidth, options.outHeight);
				options.inSampleSize = 1;
				while (side / options.inSampleSize > 3072) options.inSampleSize *= 2;
				bitmap = BitmapFactory.decodeByteArray(data, 0, data.length, options);
			}
			if (bitmap == null) return data;
			ByteArrayOutputStream output = new ByteArrayOutputStream();
			return bitmap.compress(Bitmap.CompressFormat.PNG, 100, output) ? output.toByteArray() : data;
		} catch (java.io.IOException | RuntimeException unsupported) {
			return data;
		} finally {
			if (bitmap != null) bitmap.recycle();
		}
	}

	@android.annotation.TargetApi(28)
	private static Bitmap decodeChatImage(byte[] data) throws java.io.IOException {
		return ImageDecoder.decodeBitmap(ImageDecoder.createSource(ByteBuffer.wrap(data)), (decoder, info, source) -> {
			decoder.setAllocator(ImageDecoder.ALLOCATOR_SOFTWARE);
			int w = info.getSize().getWidth(), h = info.getSize().getHeight();
			double scale = 3072.0 / Math.max(w, h);
			if (scale < 1) decoder.setTargetSize(Math.max(1, (int)(w * scale)), Math.max(1, (int)(h * scale)));
		});
	}

	private static byte[] read(Uri uri) throws Exception {
		try (InputStream input = activity.getContentResolver().openInputStream(uri)) {
			if (input == null) throw new IllegalStateException("cannot open " + uri);
			ByteArrayOutputStream output = new ByteArrayOutputStream();
			byte[] buffer = new byte[64 * 1024];
			int read;
			while ((read = input.read(buffer)) > 0) {
				output.write(buffer, 0, read);
				if (output.size() > MAX_PICK_BYTES) throw new IllegalStateException("file is larger than 16 MB");
			}
			return output.toByteArray();
		}
	}

	private static String displayName(Uri uri) {
		String name = null;
		try (android.database.Cursor cursor = activity.getContentResolver().query(uri, null, null, null, null)) {
			if (cursor != null && cursor.moveToFirst()) {
				int index = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME);
				if (index >= 0) name = cursor.getString(index);
			}
		} catch (RuntimeException ignored) {
			name = null;
		}
		if (name == null || name.isEmpty()) {
			name = uri.getLastPathSegment();
			if (name == null) name = "attachment";
			String extension = MimeTypeMap.getFileExtensionFromUrl(uri.toString());
			if (extension != null && !extension.isEmpty() && !name.contains(".")) name = name + "." + extension;
		}
		return name;
	}

	private static void secret(long sequence, int kind, String payload) {
		worker.execute(() -> {
			try {
				String name = payload;
				String value = "";
				int split = payload.indexOf('\n');
				if (split >= 0) {
					name = payload.substring(0, split);
					value = payload.substring(split + 1);
				}
				byte[] data = applySecret(kind, name, value);
				OneachNative.hostComplete(sequence, 0, kind == KIND_SECRET_GET ? "secret" : "stored", data, data.length);
			} catch (Exception error) {
				OneachNative.hostComplete(sequence, 1, String.valueOf(error), null, 0);
			}
		});
	}

	private static byte[] applySecret(int kind, String name, String value) throws Exception {
		SharedPreferences preferences = activity.getSharedPreferences("oneach", Activity.MODE_PRIVATE);
		SharedPreferences legacy = activity.getSharedPreferences("onecha", Activity.MODE_PRIVATE);
		String legacyKey = "onecha.secret." + name.replaceFirst("^oneach[.]", "onecha.");
		if (kind == KIND_SECRET_DELETE) {
			// Remove the fallback first so deleting a key cannot revive its previous value.
			if (!legacy.edit().remove(legacyKey).commit() ||
					!preferences.edit().remove(SECRET_PREFIX + name).commit()) {
				throw new java.io.IOException("Unable to remove credential");
			}
			return new byte[0];
		}
		KeyStore keyStore = KeyStore.getInstance("AndroidKeyStore");
		keyStore.load(null);
		String alias = KEY_ALIAS;
		String packed = null;
		if (kind == KIND_SECRET_GET) {
			packed = preferences.getString(SECRET_PREFIX + name, null);
			if (packed == null) {
				packed = legacy.getString(legacyKey, null);
				alias = "onecha.secrets";
			}
			if (packed == null) return new byte[0];
		} else if (!keyStore.containsAlias(KEY_ALIAS)) {
			KeyGenerator generator = KeyGenerator.getInstance("AES", "AndroidKeyStore");
			generator.init(new android.security.keystore.KeyGenParameterSpec.Builder(
				KEY_ALIAS, android.security.keystore.KeyProperties.PURPOSE_ENCRYPT | android.security.keystore.KeyProperties.PURPOSE_DECRYPT)
				.setBlockModes(android.security.keystore.KeyProperties.BLOCK_MODE_GCM)
				.setEncryptionPaddings(android.security.keystore.KeyProperties.ENCRYPTION_PADDING_NONE)
				.build());
			generator.generateKey();
		}
		SecretKey key = (SecretKey) keyStore.getKey(alias, null);
		if (kind == KIND_SECRET_SET) {
			Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
			cipher.init(Cipher.ENCRYPT_MODE, key);
			byte[] encrypted = cipher.doFinal(value.getBytes("UTF-8"));
			packed = Base64.encodeToString(cipher.getIV(), Base64.NO_WRAP) + ":" + Base64.encodeToString(encrypted, Base64.NO_WRAP);
			if (!preferences.edit().putString(SECRET_PREFIX + name, packed).commit()) {
				throw new java.io.IOException("Unable to save credential");
			}
			if (legacy.contains(legacyKey)) legacy.edit().remove(legacyKey).apply();
			return new byte[0];
		}
		String[] parts = packed.split(":", 2);
		if (parts.length != 2) return new byte[0];
		Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
		cipher.init(Cipher.DECRYPT_MODE, key, new GCMParameterSpec(128, Base64.decode(parts[0], Base64.NO_WRAP)));
		return cipher.doFinal(Base64.decode(parts[1], Base64.NO_WRAP));
	}
}
