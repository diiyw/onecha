package __JAVA_PACKAGE__;

import android.app.Activity;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Intent;
import android.content.ContentResolver;
import android.content.ContentValues;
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
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;

/**
 * OnechaHost polls commands queued by the Go runtime and answers them. Go never
 * calls into JNI, so every call here is a plain poll from the UI thread.
 */
public final class OnechaHost {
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
	private static final int REQUEST_EXPORT = 4109;
	private static File exportFile;

	private static final int REQUEST_PICK = 4107;
	private static final int MAX_PICK_BYTES = 16 * 1024 * 1024;
	private static final String KEY_ALIAS = "onecha.secrets";
	private static final String SECRET_PREFIX = "onecha.secret.";

	private static Activity activity;
	private static final ExecutorService worker = Executors.newSingleThreadExecutor();
	private static long handledSequence = 0;
	private static long pendingSequence = 0;
	private static boolean busy = false;
	private static String updatePayload;

	private OnechaHost() {}

	public static void attach(Activity host) {
		activity = host;
	}

	public static void detach() {
		activity = null;
	}

	/** Polls one pending Go command and starts it. Called once per frame. */
	public static void sync() {
		if (busy) return;
		long packed = OnechaNative.hostCommand();
		long sequence = packed >>> 8;
		if (sequence == 0 || sequence == handledSequence) return;
		handledSequence = sequence;
		pendingSequence = sequence;
		int kind = (int) (packed & 0xffL);
		switch (kind) {
			case KIND_FILES_DIR:
				OnechaNative.hostComplete(sequence, 0, activity.getFilesDir().getAbsolutePath(), null, 0);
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
				secret(sequence, kind, OnechaNative.hostCommandText());
				break;
			case KIND_SECRET_SET:
				secret(sequence, kind, OnechaNative.hostCommandText());
				break;
			case KIND_SECRET_DELETE:
				secret(sequence, kind, OnechaNative.hostCommandText());
				break;
			case KIND_INSTALL_UPDATE:
				startUpdate(sequence, OnechaNative.hostCommandText());
				break;
			case KIND_COPY_TEXT:
				copyText(sequence);
				break;
			default:
				OnechaNative.hostComplete(sequence, 1, "unknown host command", null, 0);
				break;
		}
	}

	private static void workspace(long sequence, int kind) {
		try {
			String path = new String(Base64.decode(OnechaNative.hostCommandText(), Base64.DEFAULT), StandardCharsets.UTF_8);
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
				OnechaNative.hostComplete(sequence, 0, "", null, 0);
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
			OnechaNative.hostComplete(sequence, 1, error.toString(), null, 0);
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
			values.put(MediaStore.MediaColumns.RELATIVE_PATH, "Download/Onecha");
			values.put(MediaStore.MediaColumns.IS_PENDING, 1);
			uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values);
			if (uri == null) throw new java.io.IOException("Cannot create download");
			writeExport(resolver, source, uri);
			values.clear();
			values.put(MediaStore.MediaColumns.IS_PENDING, 0);
			if (resolver.update(uri, values, null, null) != 1) throw new java.io.IOException("Cannot publish download");
			OnechaNative.hostComplete(sequence, 0, "Download/Onecha/" + displayName(uri), null, 0);
		} catch (Exception error) {
			if (uri != null) {
				try { resolver.delete(uri, null, null); } catch (RuntimeException ignored) {}
			}
			OnechaNative.hostComplete(sequence, 1, error.toString(), null, 0);
		}
	}

	private static void copyText(long sequence) {
		try {
			ClipboardManager clipboard = activity.getSystemService(ClipboardManager.class);
			byte[] bytes = Base64.decode(OnechaNative.hostCommandText(), Base64.DEFAULT);
			clipboard.setPrimaryClip(ClipData.newPlainText("Onecha", new String(bytes, StandardCharsets.UTF_8)));
			OnechaNative.hostComplete(sequence, 0, "", null, 0);
		} catch (RuntimeException error) {
			OnechaNative.hostComplete(sequence, 1, error.toString(), null, 0);
		}
	}

	private static void startUpdate(long sequence, String payload) {
		if (OnechaUpdater.needsPermission(activity)) {
			updatePayload = payload;
			busy = true;
			try {
				OnechaUpdater.requestPermission(activity);
			} catch (RuntimeException error) {
				updatePayload = null;
				busy = false;
				OnechaNative.hostComplete(sequence, 1, error.toString(), null, 0);
			}
			return;
		}
		OnechaUpdater.start(activity, worker, sequence, payload);
	}

	private static void startPick(String type) {
		if (activity == null) {
			OnechaNative.hostComplete(pendingSequence, 1, "host activity is unavailable", null, 0);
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
			OnechaNative.hostComplete(pendingSequence, 1, String.valueOf(error), null, 0);
		}
	}

	/** Delivers the picker result. Called from MainActivity.onActivityResult. */
	public static boolean onActivityResult(int requestCode, int resultCode, Intent data) {
		if (requestCode == OnechaUpdater.REQUEST_INSTALL_PERMISSION) {
			String payload = updatePayload;
			updatePayload = null;
			busy = false;
			if (payload != null && !OnechaUpdater.needsPermission(activity)) {
				OnechaUpdater.start(activity, worker, pendingSequence, payload);
			} else if (payload != null) {
				OnechaNative.hostComplete(pendingSequence, 1, activity.getString(R.string.update_permission_required), null, 0);
			}
			return true;
		}
		if (requestCode != REQUEST_PICK && requestCode != REQUEST_EXPORT) return false;
		final File source = exportFile;
		exportFile = null;
		busy = false;
		final long sequence = pendingSequence;
		if (resultCode != Activity.RESULT_OK || data == null || data.getData() == null) {
			OnechaNative.hostComplete(sequence, 1, "cancelled", null, 0);
			return true;
		}
		final Uri uri = data.getData();
		if (requestCode == REQUEST_EXPORT) {
			if (source == null) return true;
			final ContentResolver resolver = activity.getContentResolver();
			worker.execute(() -> {
				try {
					writeExport(resolver, source, uri);
					OnechaNative.hostComplete(sequence, 0, "", null, 0);
				} catch (Exception e) {
					OnechaNative.hostComplete(sequence, 1, e.toString(), null, 0);
				}
			});
			return true;
		}
		worker.execute(() -> {
			try {
				byte[] bytes = read(uri);
				OnechaNative.hostComplete(sequence, 0, displayName(uri), bytes, bytes.length);
			} catch (Exception error) {
				OnechaNative.hostComplete(sequence, 1, String.valueOf(error), null, 0);
			}
		});
		return true;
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
				OnechaNative.hostComplete(sequence, 0, kind == KIND_SECRET_GET ? "secret" : "stored", data, data.length);
			} catch (Exception error) {
				OnechaNative.hostComplete(sequence, 1, String.valueOf(error), null, 0);
			}
		});
	}

	private static byte[] applySecret(int kind, String name, String value) throws Exception {
		KeyStore keyStore = KeyStore.getInstance("AndroidKeyStore");
		keyStore.load(null);
		if (kind == KIND_SECRET_DELETE) {
			activity.getSharedPreferences("onecha", Activity.MODE_PRIVATE).edit().remove(SECRET_PREFIX + name).apply();
			return new byte[0];
		}
		if (!keyStore.containsAlias(KEY_ALIAS)) {
			KeyGenerator generator = KeyGenerator.getInstance("AES", "AndroidKeyStore");
			generator.init(new android.security.keystore.KeyGenParameterSpec.Builder(
				KEY_ALIAS, android.security.keystore.KeyProperties.PURPOSE_ENCRYPT | android.security.keystore.KeyProperties.PURPOSE_DECRYPT)
				.setBlockModes(android.security.keystore.KeyProperties.BLOCK_MODE_GCM)
				.setEncryptionPaddings(android.security.keystore.KeyProperties.ENCRYPTION_PADDING_NONE)
				.build());
			generator.generateKey();
		}
		SecretKey key = (SecretKey) keyStore.getKey(KEY_ALIAS, null);
		android.content.SharedPreferences preferences = activity.getSharedPreferences("onecha", Activity.MODE_PRIVATE);
		if (kind == KIND_SECRET_SET) {
			Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
			cipher.init(Cipher.ENCRYPT_MODE, key);
			byte[] encrypted = cipher.doFinal(value.getBytes("UTF-8"));
			String packed = Base64.encodeToString(cipher.getIV(), Base64.NO_WRAP) + ":" + Base64.encodeToString(encrypted, Base64.NO_WRAP);
			if (!preferences.edit().putString(SECRET_PREFIX + name, packed).commit()) {
				throw new java.io.IOException("Unable to save credential");
			}
			return new byte[0];
		}
		String packed = preferences.getString(SECRET_PREFIX + name, null);
		if (packed == null) return new byte[0];
		String[] parts = packed.split(":", 2);
		if (parts.length != 2) return new byte[0];
		Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
		cipher.init(Cipher.DECRYPT_MODE, key, new GCMParameterSpec(128, Base64.decode(parts[0], Base64.NO_WRAP)));
		return cipher.doFinal(Base64.decode(parts[1], Base64.NO_WRAP));
	}
}
