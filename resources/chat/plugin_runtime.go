package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"github.com/hajimehoshi/ekuma"
)

type pluginPermissions struct {
	Read    bool `json:"filesystemRead,omitempty"`
	Write   bool `json:"filesystemWrite,omitempty"`
	Network bool `json:"network,omitempty"`
	Shell   bool `json:"shell,omitempty"`
}
type pluginScript struct {
	Entry       string             `json:"entry"`
	Source      string             `json:"source"`
	Permissions pluginPermissions  `json:"permissions"`
	Definitions []pluginDefinition `json:"definitions,omitempty"`
}

func (s *pluginScript) privileged() bool {
	p := s.Permissions
	return p.Write || p.Network || p.Shell
}

type pluginDefinition struct {
	Name        string          `json:"name"`
	Path        []string        `json:"path,omitempty"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"inputSchema"`
}

func validAlias(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsFunc(s, func(c rune) bool {
		return !unicode.IsLetter(c) && !unicode.IsDigit(c) && !strings.ContainsRune("-_.", c)
	})
}
func (r *toolRuntime) registerPlugin(p *Plugin) error {
	if p.Script == nil {
		return nil
	}
	commandNames := map[string]struct{}{}
	tools := map[string]tool{}
	for _, d := range p.Script.Definitions {
		t := tool{Name: d.Name, Description: d.Description, Schema: d.Schema, Plugin: p}
		key := d.Name
		if len(d.Path) > 0 {
			path := strings.ToLower(strings.Join(d.Path, " "))
			for _, part := range d.Path {
				if !validAlias(part) {
					return appError("error.pluginCommandPath", path)
				}
			}
			_, exists := r.commandNames[path]
			_, duplicate := commandNames[path]
			if exists || duplicate || strings.HasPrefix(path, "use ") || strings.HasPrefix(path, "shell ") {
				return appError("error.pluginCommandConflict", path)
			}
			t.Command = path
			t.Name = path
			key = "command:" + path
			commandNames[path] = struct{}{}
		} else if !validAlias(d.Name) {
			return appError("error.pluginToolName", d.Name)
		}
		id := sha256.Sum256([]byte(p.ID + "\x00" + key))
		alias := fmt.Sprintf("plugin_%x", id[:16])
		if _, ok := tools[alias]; ok {
			return appError("error.pluginDuplicateTool", key)
		}
		description := useExample("plugin", p.ID, t.Name)
		if t.Command != "" {
			description = t.Command
		}
		t.Description = strings.TrimSpace(description + " " + t.Description)
		tools[alias] = t
	}
	maps.Copy(r.commandNames, commandNames)
	maps.Copy(r.tools, tools)
	return nil
}

type pluginJob struct {
	Script        *pluginScript
	Name, Command string
	Arguments     json.RawMessage
	Roots         []string
}

func invokePlugin(ctx context.Context, t tool, roots []string, args json.RawMessage) (string, error) {
	return runPlugin(ctx, pluginJob{Script: t.Plugin.Script, Name: t.Name, Command: t.Command, Arguments: args, Roots: roots})
}

// Desktop builds launch the same executable in worker mode. Only JSON crosses
// the process boundary. The mobile host runs explicitly trusted packages in a VM.
const pluginWorkerArg = "--oneach-plugin-worker"

func init() {
	if len(os.Args) != 2 || (os.Args[1] != pluginWorkerArg && os.Args[1] != "--onecha-plugin-worker") {
		return
	}
	var job pluginJob
	err := json.NewDecoder(io.LimitReader(os.Stdin, 64<<20)).Decode(&job)
	var output string
	if err == nil {
		output, err = evaluatePlugin(context.Background(), job)
	}
	if err != nil {
		fmt.Fprint(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Fprint(os.Stdout, output)
	os.Exit(0)
}

func runPlugin(ctx context.Context, job pluginJob) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if mobileHost() {
		return evaluatePlugin(ctx, job)
	}
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, path, pluginWorkerArg)
	configureCommand(cmd)
	cmd.WaitDelay = time.Second
	payload, err := json.Marshal(job)
	if err != nil {
		return "", err
	}
	cmd.Stdin = bytes.NewReader(payload)
	out, diagnostic := boundedOutput{limit: maxResourceBytes}, boundedOutput{limit: 4096}
	cmd.Stdout, cmd.Stderr = &out, &diagnostic
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", appError("error.pluginExecution", err, diagnostic.String())
	}
	if out.truncated {
		return "", appError("error.pluginOutputSize")
	}
	return out.String(), nil
}

//go:embed plugin_api.js
var pluginAPI string

func evaluatePlugin(ctx context.Context, job pluginJob) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if job.Script == nil {
		return "", appError("error.pluginScriptMissing")
	}
	var vm ekuma.VM
	script := job.Script
	discovered := job.Name == ""
	bridge := vm.FuncOf("hostCall", func(ctx context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
		if discovered || len(args) != 3 {
			return nil, appError("error.pluginRegistrationHostCall")
		}
		op, path, data := args[0].String(), args[1].String(), args[2].String()
		perm := script.Permissions
		switch {
		case op == "read" && perm.Read:
			return readRootFile(ctx, job.Roots, path, "", "")
		case op == "write" && perm.Write:
			return nil, writeRootFile(job.Roots, path, data)
		case op == "shell" && perm.Shell:
			return (shellRequest{Command: path}).run(ctx, job.Roots)
		case op == "http" && perm.Network:
			u, err := url.Parse(path)
			if err != nil {
				return nil, err
			}
			var flags map[string]string
			if err := json.Unmarshal([]byte(data), &flags); err != nil {
				return nil, err
			}
			return readHTTPResource(ctx, u, flags)
		default:
			return nil, appError("error.pluginPermission", op)
		}
	})
	if err := vm.Global().Set(ctx, "hostCall", bridge); err != nil {
		return "", err
	}
	eval := func(name, source string) (ekuma.Value, error) {
		program, err := vm.ParseScript(ctx, name, source)
		if err != nil {
			return ekuma.Undefined(), err
		}
		return program.Evaluate(ctx)
	}
	dispatch, err := eval("oneach-api.js", pluginAPI)
	if err != nil {
		return "", err
	}
	if _, err = eval(script.Entry, script.Source); err != nil {
		return "", err
	}
	args := "{}"
	if len(job.Arguments) > 0 {
		args = string(job.Arguments)
	}
	v, err := dispatch.Invoke(ctx, job.Name, job.Command, args)
	if err != nil {
		return "", err
	}
	if v.IsPromise() {
		state, result := v.PromiseState()
		if state == ekuma.PromiseRejected {
			return "", appError("error.pluginException", result.String())
		}
		if state != ekuma.PromiseFulfilled {
			return "", appError("error.pluginPromise")
		}
		v = result
	}
	output := v.String()
	if len(output) > maxResourceBytes {
		return "", appError("error.pluginOutputSize")
	}
	return output, nil
}

func checkPluginCommands(plugins []Plugin) error {
	r := toolRuntime{commandNames: builtinCommandNames(), tools: map[string]tool{}}
	for i := range plugins {
		p := &plugins[i]
		if p.Enabled {
			if err := r.registerPlugin(p); err != nil {
				return fmt.Errorf("%s：%w", p.Name, err)
			}
		}
	}
	return nil
}
