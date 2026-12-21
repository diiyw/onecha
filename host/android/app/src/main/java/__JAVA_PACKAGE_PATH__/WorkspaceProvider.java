package __JAVA_PACKAGE__;

import android.content.Context;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.CancellationSignal;
import android.os.FileObserver;
import android.os.ParcelFileDescriptor;
import android.provider.DocumentsContract;
import android.provider.DocumentsContract.Document;
import android.provider.DocumentsContract.Root;
import android.provider.DocumentsProvider;
import android.webkit.MimeTypeMap;
import android.system.Os;
import android.system.OsConstants;
import android.system.ErrnoException;
import java.util.LinkedList;

import java.io.File;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.util.Locale;

/** Expose only the workspace as a writable root in the system Files app. */
public final class WorkspaceProvider extends DocumentsProvider {
	private static final String ROOT = "workspace";
	private static final String[] ROOT_COLUMNS = {
		Root.COLUMN_ROOT_ID, Root.COLUMN_DOCUMENT_ID, Root.COLUMN_TITLE,
		Root.COLUMN_ICON, Root.COLUMN_FLAGS, Root.COLUMN_MIME_TYPES, Root.COLUMN_AVAILABLE_BYTES
	};
	private static final String[] DOC_COLUMNS = {
		Document.COLUMN_DOCUMENT_ID, Document.COLUMN_DISPLAY_NAME, Document.COLUMN_MIME_TYPE,
		Document.COLUMN_FLAGS, Document.COLUMN_LAST_MODIFIED, Document.COLUMN_SIZE
	};
	private File root;

	static Uri directoryUri(Context context, String relative) {
		String id = relative.equals(".") ? ROOT : ROOT + "/" + relative;
		return DocumentsContract.buildDocumentUri(context.getPackageName() + ".workspace", id);
	}

	@Override public boolean onCreate() {
		root = new File(getContext().getFilesDir(), ROOT);
		return true;
	}

	private static boolean validName(String name) {
		return name != null && !name.isEmpty() && !name.equals(".") && !name.equals("..")
			&& !name.startsWith(".oneach-") && !name.startsWith(".onecha-") && !name.contains("/") && !name.contains("\\")
			&& name.indexOf(0) < 0;
	}

	// The OS can alias the parent of getFilesDir(). Check the workspace
	// components themselves without following any symbolic links.
	private static void checkEntry(File file) throws FileNotFoundException {
		try {
			int mode = Os.lstat(file.getPath()).st_mode;
			if (!OsConstants.S_ISDIR(mode) && !OsConstants.S_ISREG(mode)) {
				throw new FileNotFoundException(file.getName());
			}
		} catch (ErrnoException e) {
			throw new FileNotFoundException(e.getMessage());
		}
	}

	private File resolve(String id) throws FileNotFoundException {
		if (id == null || (!ROOT.equals(id) && !id.startsWith(ROOT + "/"))) throw new FileNotFoundException(id);
		File file = root;
		if (!file.isDirectory() && !file.mkdir() && !file.isDirectory()) throw new FileNotFoundException(id);
		checkEntry(file);
		if (!ROOT.equals(id)) {
			for (String name : id.substring(ROOT.length() + 1).split("/", -1)) {
				if (!validName(name)) throw new FileNotFoundException(id);
				file = new File(file, name);
				checkEntry(file);
			}
		}
		return file;
	}

	@Override public DocumentsContract.Path findDocumentPath(String parentId, String id) throws FileNotFoundException {
		resolve(id);
		String start = parentId == null ? ROOT : parentId;
		if (!id.equals(start) && !id.startsWith(start + "/")) throw new FileNotFoundException(id);
		LinkedList<String> parts = new LinkedList<>();
		parts.addFirst(id);
		while (!id.equals(start)) {
			id = id.substring(0, id.lastIndexOf('/'));
			parts.addFirst(id);
		}
		return new DocumentsContract.Path(parentId == null ? ROOT : null, parts);
	}

	static String mime(String name) {
		String ext = name.substring(name.lastIndexOf('.') + 1).toLowerCase(Locale.ROOT);
		if (ext.equals("md") || ext.equals("markdown")) return "text/markdown";
		String type = MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext);
		return type == null ? "application/octet-stream" : type;
	}

	@Override public Cursor queryRoots(String[] projection) throws FileNotFoundException {
		MatrixCursor cursor = new MatrixCursor(projection == null ? ROOT_COLUMNS : projection);
		cursor.newRow().add(Root.COLUMN_ROOT_ID, ROOT).add(Root.COLUMN_DOCUMENT_ID, ROOT)
			.add(Root.COLUMN_TITLE, getContext().getString(R.string.app_name))
			.add(Root.COLUMN_ICON, R.mipmap.ic_launcher)
			.add(Root.COLUMN_FLAGS, Root.FLAG_SUPPORTS_CREATE | Root.FLAG_SUPPORTS_IS_CHILD)
			.add(Root.COLUMN_MIME_TYPES, "*/*")
			.add(Root.COLUMN_AVAILABLE_BYTES, resolve(ROOT).getUsableSpace());
		return cursor;
	}

	private void addDocument(MatrixCursor cursor, String id) throws FileNotFoundException {
		File file = resolve(id);
		int flags = file.isDirectory() ? Document.FLAG_DIR_SUPPORTS_CREATE : Document.FLAG_SUPPORTS_WRITE;
		if (!ROOT.equals(id)) flags |= Document.FLAG_SUPPORTS_RENAME | Document.FLAG_SUPPORTS_DELETE;
		cursor.newRow().add(Document.COLUMN_DOCUMENT_ID, id)
			.add(Document.COLUMN_DISPLAY_NAME, ROOT.equals(id) ? getContext().getString(R.string.app_name) : file.getName())
			.add(Document.COLUMN_MIME_TYPE, file.isDirectory() ? Document.MIME_TYPE_DIR : mime(file.getName()))
			.add(Document.COLUMN_FLAGS, flags).add(Document.COLUMN_LAST_MODIFIED, file.lastModified())
			.add(Document.COLUMN_SIZE, file.isDirectory() ? null : file.length());
	}

	@Override public Cursor queryDocument(String id, String[] projection) throws FileNotFoundException {
		MatrixCursor cursor = new MatrixCursor(projection == null ? DOC_COLUMNS : projection);
		addDocument(cursor, id);
		return cursor;
	}

	@Override public Cursor queryChildDocuments(String id, String[] projection, String sortOrder) throws FileNotFoundException {
		File dir = resolve(id);
		String[] names = dir.list();
		if (names == null) throw new FileNotFoundException(id);
		Uri children = DocumentsContract.buildChildDocumentsUri(getContext().getPackageName() + ".workspace", id);
		// Watch only while Files has this directory open, including writes from Go.
		int events = FileObserver.CLOSE_WRITE | FileObserver.CREATE | FileObserver.DELETE
			| FileObserver.MOVED_FROM | FileObserver.MOVED_TO;
		FileObserver watcher = new FileObserver(dir.getPath(), events) {
			@Override public void onEvent(int event, String name) {
				if (validName(name)) getContext().getContentResolver().notifyChange(children, null);
			}
		};
		MatrixCursor cursor = new MatrixCursor(projection == null ? DOC_COLUMNS : projection) {
			@Override public void close() {
				watcher.stopWatching();
				super.close();
			}
		};
		cursor.setNotificationUri(getContext().getContentResolver(), children);
		watcher.startWatching();
		for (String name : names) {
			if (!validName(name)) continue;
			try {
				addDocument(cursor, id + "/" + name);
			} catch (FileNotFoundException ignored) {
				// A link, special file or an entry removed during enumeration.
			}
		}
		return cursor;
	}

	@Override public boolean isChildDocument(String parentId, String id) {
		try {
			return id.startsWith(parentId + "/") && resolve(parentId).isDirectory() && resolve(id).exists();
		} catch (FileNotFoundException e) {
			return false;
		}
	}

	@Override public ParcelFileDescriptor openDocument(String id, String mode, CancellationSignal signal)
			throws FileNotFoundException {
		File file = resolve(id);
		if (!file.isFile()) throw new FileNotFoundException(id);
		return ParcelFileDescriptor.open(file, ParcelFileDescriptor.parseMode(mode));
	}

	@Override public String createDocument(String parentId, String mimeType, String name) throws FileNotFoundException {
		if (!validName(name)) throw new FileNotFoundException(name);
		File file = new File(resolve(parentId), name);
		try {
			if (Document.MIME_TYPE_DIR.equals(mimeType) ? file.mkdir() : file.createNewFile()) {
				return parentId + "/" + name;
			}
		} catch (IOException e) {
			throw new FileNotFoundException(e.getMessage());
		}
		throw new FileNotFoundException(name);
	}

	@Override public String renameDocument(String id, String name) throws FileNotFoundException {
		if (ROOT.equals(id) || !validName(name)) throw new FileNotFoundException(id);
		File file = resolve(id);
		File next = new File(file.getParentFile(), name);
		if (next.exists() || !file.renameTo(next)) throw new FileNotFoundException(name);
		return id.substring(0, id.lastIndexOf('/') + 1) + name;
	}

	@Override public void deleteDocument(String id) throws FileNotFoundException {
		if (ROOT.equals(id) || !resolve(id).delete()) throw new FileNotFoundException(id);
	}
}
