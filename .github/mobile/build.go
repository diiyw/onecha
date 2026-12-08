// Command build invokes the Onix packager for CI.
package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"

	"github.com/onix-engine/onix/editor"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: build <android|ios>")
	}
	root, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	options := editor.DefaultBuildOptions(root)
	options.Platform = editor.BuildPlatform(os.Args[1])
	options.Mode = editor.BuildModeRelease
	options.AppName = "Onecha"
	options.JavaPackage = "dev.onix.onecha"
	options.Progress = func(p editor.BuildProgress) { fmt.Println(p.Message) }
	switch options.Platform {
	case editor.BuildPlatformAndroid:
		options.AndroidSDK = os.Getenv("ANDROID_HOME")
		options.AndroidNDK = os.Getenv("ONECHA_ANDROID_NDK")
		// Match the alignment used by the CMake bridge on 16 KB Android devices.
		flags := os.Getenv("CGO_LDFLAGS") + " -Wl,-z,max-page-size=16384 -Wl,-z,common-page-size=16384"
		if err := os.Setenv("CGO_LDFLAGS", strings.TrimSpace(flags)); err != nil {
			log.Fatal(err)
		}
	case editor.BuildPlatformIOS:
		sdk, err := exec.Command("xcrun", "--sdk", "iphoneos", "--show-sdk-path").Output()
		if err != nil {
			log.Fatal(err)
		}
		flags := "-isysroot " + strings.TrimSpace(string(sdk)) + " -miphoneos-version-min=15.0"
		for name, value := range map[string]string{
			"CC":          "xcrun --sdk iphoneos clang",
			"CXX":         "xcrun --sdk iphoneos clang++",
			"CGO_CFLAGS":  "-O2 " + flags,
			"CGO_LDFLAGS": flags,
		} {
			if err := os.Setenv(name, value); err != nil {
				log.Fatal(err)
			}
		}
	default:
		log.Fatalf("unsupported platform %q", options.Platform)
	}
	if _, err := editor.BuildProject(options); err != nil {
		log.Fatal(err)
	}
}
