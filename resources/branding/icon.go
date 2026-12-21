package branding

import _ "embed"

// The PNG preserves the SVG's luminance mask in Onix.
//
//go:generate gdk-pixbuf-thumbnailer -s 256 oneach-app-icon.svg oneach-app-icon.png
//go:embed oneach-app-icon.png
var AppIconPNG []byte
