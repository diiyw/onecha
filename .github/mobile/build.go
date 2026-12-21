// Command build invokes the Onix mobile packager.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/onix-engine/onix/editor"
)

func main() {
	modelsReady := flag.Bool("models-ready", false, "use the model catalog prepared for this build")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: build [-models-ready] <android|ios>")
	}
	root, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	options := editor.DefaultBuildOptions(root)
	options.Platform = editor.BuildPlatform(flag.Arg(0))
	options.Mode = editor.BuildModeRelease
	options.AppName = "Oneach"
	options.JavaPackage = "dev.onix.oneach"
	options.Progress = func(p editor.BuildProgress) { fmt.Println(p.Message) }
	switch options.Platform {
	case editor.BuildPlatformAndroid:
		options.AndroidSDK = os.Getenv("ANDROID_HOME")
		options.AndroidNDK = os.Getenv("ONEACH_ANDROID_NDK")
		if options.AndroidNDK == "" {
			options.AndroidNDK = os.Getenv("ONECHA_ANDROID_NDK")
		}
		// Match the alignment used by the CMake bridge on 16 KB Android devices.
		flags := os.Getenv("CGO_LDFLAGS") + " -Wl,-z,max-page-size=16384 -Wl,-z,common-page-size=16384"
		if err := os.Setenv("CGO_LDFLAGS", strings.TrimSpace(flags)); err != nil {
			log.Fatal(err)
		}
	case editor.BuildPlatformIOS:
		modFile, err := iosModuleFile(root)
		if err != nil {
			log.Fatal(err)
		}
		defer os.RemoveAll(filepath.Dir(modFile))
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
			"GOFLAGS":     strings.TrimSpace(os.Getenv("GOFLAGS") + " -modfile=" + modFile),
		} {
			if err := os.Setenv(name, value); err != nil {
				log.Fatal(err)
			}
		}
	default:
		log.Fatalf("unsupported platform %q", options.Platform)
	}
	if !*modelsReady {
		update := exec.Command("python3", "scripts/update_models.py", "--allow-stale")
		update.Stdout, update.Stderr = os.Stdout, os.Stderr
		if err := update.Run(); err != nil {
			log.Fatalf("update model catalog: %v", err)
		}
	}
	if _, err := editor.BuildProject(options); err != nil {
		log.Fatal(err)
	}
}

// Onix v0.23.0's iOS template needs its Metal surface functions and must
// exclude the macOS-only AppKit source when Go matches the darwin tag.
func iosModuleFile(project string) (string, error) {
	const module = "github.com/onix-engine/onix"
	locate := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", module)
	locate.Dir = project
	dir, err := locate.Output()
	if err != nil {
		return "", err
	}
	temporary, err := os.MkdirTemp("", "oneach-ios-*")
	if err != nil {
		return "", err
	}
	engine := filepath.Join(temporary, "onix")
	if err := os.CopyFS(engine, os.DirFS(strings.TrimSpace(string(dir)))); err != nil {
		return "", err
	}
	file := filepath.Join(engine, "window", "macos_native.m")
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	old := []byte("//go:build darwin\n")
	if !bytes.HasPrefix(data, old) {
		return "", fmt.Errorf("unexpected build constraint in %s", file)
	}
	if err := os.WriteFile(file, bytes.Replace(data, old, []byte("//go:build darwin && !ios\n"), 1), 0o644); err != nil {
		return "", err
	}
	if err := patchIOSSurface(engine); err != nil {
		return "", err
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		contents, err := os.ReadFile(filepath.Join(project, name))
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(temporary, name), contents, 0o644); err != nil {
			return "", err
		}
	}
	modFile := filepath.Join(temporary, "go.mod")
	cmd := exec.Command("go", "mod", "edit", "-modfile="+modFile, "-replace", module+"="+engine)
	cmd.Dir = project
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("set iOS module replacement: %w: %s", err, output)
	}
	return modFile, nil
}

func patchIOSSurface(engine string) error {
	const source = `//go:build ios && cgo

package window

import "github.com/onix-engine/onix/render"

func SetMetalSurface(layer uintptr, width, height int) error {
	if layer == 0 || width <= 0 || height <= 0 {
		return nil
	}
	driver, err := render.NewMetalDriver(render.MetalSurface{
		Layer: layer, Width: width, Height: height,
	})
	if err != nil {
		return err
	}
	return attachNativeSurface(layer, width, height, driver)
}

func ClearMetalSurface() {
	ClearNativeSurface()
}
`
	return os.WriteFile(filepath.Join(engine, "window", "surface_ios.go"), []byte(source), 0o644)
}
