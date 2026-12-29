package __JAVA_PACKAGE__;

/** JNI declarations for the Oneach host bridge exported by the Go runtime. */
public final class OneachNative {
	private OneachNative() {}

	static native int textEditFlags();
	static native String textEditValue();
	static native void setWindowInsets(float top, float keyboard);
	static native void setTimeZone(String identifier, int offsetSeconds);
	static final int LIGHT_THEME = 1;
	static final int REPLY_WORKING = 2;
	static final int WORKSPACE_BACK = 4;
	static native int frameFlags();
	static native void workspaceBack();
	static native boolean webMenu(float[] rect);
	static native long setBackground(boolean background);
	static native String nextReply(long token);
	static native void openReply(String id);
	static native boolean imageTouch(boolean start, int count, float x, float y, float x2, float y2);

	public static long hostCommand() { return nativeHostCommand(); }
	public static String hostCommandText() { return nativeHostCommandText(); }
	public static void hostComplete(long sequence, int status, String text, byte[] data, int length) {
		nativeHostComplete(sequence, status, text, data, length);
	}

	private static native long nativeHostCommand();
	private static native String nativeHostCommandText();
	private static native void nativeHostComplete(long sequence, int status, String text, byte[] data, int length);
}
