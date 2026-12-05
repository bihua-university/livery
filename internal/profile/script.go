package profile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moejs"
	"gopkg.in/yaml.v3"

	"github.com/bihua-university/livery/internal/model"
)

// DefaultScriptTemplate is prefilled when opening a new Global Script or Profile Script.
const DefaultScriptTemplate = `// Define main function (script entry)
function main(config, profileName) {
  return config;
}
`

// ScriptScope identifies whether a script failure came from the Global Script or a Profile Script.
type ScriptScope string

const (
	ScriptScopeGlobal  ScriptScope = "global"
	ScriptScopeProfile ScriptScope = "profile"
)

// ScriptError wraps a failure from executing a specific extension script.
type ScriptError struct {
	Scope     ScriptScope
	ProfileID string
	Err       error
}

func (e *ScriptError) Error() string {
	if e.Scope == ScriptScopeProfile {
		return fmt.Sprintf("profile script: %v", e.Err)
	}
	return fmt.Sprintf("global script: %v", e.Err)
}

func (e *ScriptError) Unwrap() error { return e.Err }

// ScriptLogFunc receives console.* messages emitted by extension scripts.
type ScriptLogFunc func(level, msg string)

type mihomoScripts struct {
	GlobalSource  string
	ProfileSource string
	TimeoutMs     int
	OnLog         ScriptLogFunc
}

const scriptMemoryLimit = 64 << 20

var (
	lookupMainOnce   sync.Once
	lookupMainScript *moejs.Script
	lookupMainErr    error
)

func getLookupMainScript() (*moejs.Script, error) {
	lookupMainOnce.Do(func() {
		// Resolves global function, var, let, and const bindings uniformly.
		lookupMainScript, lookupMainErr = moejs.CompileScript("lookup_main.js", `typeof main === "function" ? main : undefined`)
	})
	return lookupMainScript, lookupMainErr
}

func runMihomoScript(scope ScriptScope, profileID, profileName, source string, cfg map[string]any, timeoutMs int, onLog ScriptLogFunc) (map[string]any, error) {
	if strings.TrimSpace(source) == "" {
		return cfg, nil
	}
	if timeoutMs < model.MinScriptTimeoutMs || timeoutMs > model.MaxScriptTimeoutMs {
		timeoutMs = model.DefaultScriptTimeoutMs
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	wrapErr := func(err error) error {
		return &ScriptError{Scope: scope, ProfileID: profileID, Err: err}
	}

	scriptName := "global_script.js"
	logPrefix := "[global] "
	if scope == ScriptScopeProfile {
		scriptName = "profile_script.js"
		logPrefix = fmt.Sprintf("[%s] ", profileName)
	}

	compiled, err := moejs.CompileScriptWith(scriptName, source, moejs.CompileOptions{Context: ctx})
	if err != nil {
		return nil, wrapErr(formatScriptErr(err, timeout))
	}
	lookup, err := getLookupMainScript()
	if err != nil {
		return nil, wrapErr(err)
	}

	rawJSON, err := json.Marshal(cfg)
	if err != nil {
		return nil, wrapErr(fmt.Errorf("encode config for script: %w", err))
	}

	rt := moejs.NewRuntime(moejs.Options{MemoryLimit: scriptMemoryLimit})
	if err := installScriptConsole(rt, logPrefix, onLog); err != nil {
		return nil, wrapErr(err)
	}

	var outJSON []byte
	runErr := rt.RunContext(ctx, func(rt *moejs.Runtime) error {
		if _, err := rt.RunScript(compiled); err != nil {
			return err
		}
		mainVal, err := rt.RunScript(lookup)
		if err != nil {
			return err
		}
		if !mainVal.IsObject() || !mainVal.AsObject().IsCallable() {
			return errors.New("main(config, profileName) function is not defined")
		}
		cfgVal, err := rt.ParseJSON(rawJSON)
		if err != nil {
			return fmt.Errorf("parse config in script: %w", err)
		}
		res, err := rt.CallFunction(mainVal, moejs.Undefined(), cfgVal, moejs.String(profileName))
		if err != nil {
			return err
		}
		if !res.IsObject() || res.IsNull() {
			return errors.New("main() must return a config object")
		}
		encoded, err := rt.AppendJSON(nil, res)
		if err != nil {
			return fmt.Errorf("encode script result: %w", err)
		}
		outJSON = append([]byte(nil), encoded...)
		return nil
	})
	if runErr != nil {
		return nil, wrapErr(formatScriptErr(runErr, timeout))
	}

	// Unmarshal JSON through yaml.v3 so integer fields remain Go int instead of float64.
	var nextCfg map[string]any
	if err := yaml.Unmarshal(outJSON, &nextCfg); err != nil || nextCfg == nil {
		return nil, wrapErr(errors.New("main() must return a plain config object"))
	}
	return nextCfg, nil
}

func installScriptConsole(rt *moejs.Runtime, prefix string, onLog ScriptLogFunc) error {
	logFn := func(level string) moejs.NativeFunc {
		return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			if onLog == nil {
				return moejs.Undefined(), nil
			}
			parts := make([]string, len(args))
			for i, arg := range args {
				parts[i] = formatConsoleArg(rt, arg)
			}
			onLog(level, prefix+strings.Join(parts, " "))
			return moejs.Undefined(), nil
		}
	}
	return rt.SetGlobal("console", map[string]any{
		"log":   logFn("info"),
		"info":  logFn("info"),
		"warn":  logFn("warning"),
		"error": logFn("error"),
		"debug": logFn("debug"),
	})
}

func formatConsoleArg(rt *moejs.Runtime, v moejs.Value) string {
	if v.IsObject() && !v.IsNull() {
		if encoded, err := rt.AppendJSON(nil, v); err == nil {
			return string(encoded)
		}
	}
	return v.String()
}

func formatScriptErr(err error, timeout time.Duration) error {
	var interrupted *moejs.InterruptedError
	if errors.As(err, &interrupted) {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("execution timed out after %s", timeout)
		}
		var memErr *moejs.MemoryLimitError
		if errors.As(err, &memErr) {
			return errors.New("script exceeded memory limit")
		}
		return fmt.Errorf("execution interrupted: %w", err)
	}
	return err
}
