package branding

import _ "embed"

// The PNG preserves the SVG's luminance mask in Onix.
//
//go:generate gdk-pixbuf-thumbnailer -s 256 onecha-app-icon.svg onecha-app-icon.png
//go:embed onecha-app-icon.png
var AppIconPNG []byte
