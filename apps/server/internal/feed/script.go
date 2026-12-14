package feed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/dop251/goja"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
)

// RunScriptCommand is the argument that makes the binary serve one script job on stdin instead of starting Fidus.
const RunScriptCommand = "run-script"

const (
	// scriptMemory caps the child's address space; past it the child dies, not Fidus.
	scriptMemory = 1 << 30
	// scriptHeap is where the child's garbage collector starts working hard.
	scriptHeap = 256 << 20
	maxJob     = 2*maxResponse + 1<<20
	maxResult  = 2*maxResponse + 1<<20
	// killGrace is how long past its own limit the child gets before it is killed from outside.
	killGrace = 5 * time.Second
)

type scriptJob struct {
	Source    string            `json:"source"`
	Status    int               `json:"status"`
	Headers   map[string]string `json:"headers"`
	Body      string            `json:"body"`
	Cursor    string            `json:"cursor"`
	Since     string            `json:"since"`
	TimeoutMS int64             `json:"timeout_ms"`
}

type scriptResult struct {
	Output string   `json:"output"`
	Logs   []string `json:"logs"`
	Error  string   `json:"error"`
}

// ServeScript runs one job read from in and writes the result to out. It is the child side of runScript: the owner's
// script runs in its own process, so a script that eats memory or crashes takes down only that process.
func ServeScript(in io.Reader, out io.Writer) int {
	limitMemory()
	var job scriptJob
	if err := json.NewDecoder(io.LimitReader(in, maxJob)).Decode(&job); err != nil {
		return 2
	}
	if err := json.NewEncoder(out).Encode(execute(job)); err != nil {
		return 2
	}
	return 0
}

func execute(job scriptJob) scriptResult {
	prog, err := goja.Compile("script.js", job.Source, true)
	if err != nil {
		return scriptResult{Error: "The script does not compile: " + firstLine(err.Error())}
	}
	vm := goja.New()
	vm.SetMaxCallStackSize(maxStack)
	var logs []string
	console := vm.NewObject()
	_ = console.Set("log", func(call goja.FunctionCall) goja.Value {
		if len(logs) >= maxLogs {
			return goja.Undefined()
		}
		parts := make([]string, len(call.Arguments))
		for i, a := range call.Arguments {
			parts[i] = a.String()
		}
		line := strings.Join(parts, " ")
		if len(line) > maxLogLine {
			line = strings.ToValidUTF8(line[:maxLogLine], "") + "…"
		}
		logs = append(logs, line)
		return goja.Undefined()
	})
	_ = vm.Set("console", console)

	timeout := time.Duration(job.TimeoutMS) * time.Millisecond
	timer := time.AfterFunc(timeout, func() { vm.Interrupt("timeout") })
	defer timer.Stop()

	// noJSON says why response.json is null, for a script that reads it anyway.
	var noJSON string
	fail := func(err error) scriptResult {
		var interrupted *goja.InterruptedError
		if errors.As(err, &interrupted) {
			return scriptResult{Logs: logs, Error: fmt.Sprintf("The script ran longer than %s and was stopped", timeout)}
		}
		msg := "The script failed: " + firstLine(err.Error())
		if noJSON != "" && strings.Contains(msg, "TypeError") {
			msg += "; response.json is null: " + noJSON
		}
		return scriptResult{Logs: logs, Error: msg}
	}
	if _, err := vm.RunProgram(prog); err != nil {
		return fail(err)
	}
	transform, ok := goja.AssertFunction(vm.Get("transform"))
	if !ok {
		return scriptResult{Logs: logs, Error: "The script must define function transform(response, context)"}
	}
	response := vm.NewObject()
	_ = response.Set("status", job.Status)
	_ = response.Set("headers", job.Headers)
	_ = response.Set("body", job.Body)
	parsed := goja.Null()
	if looksJSON(job.Body) {
		parse, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("parse"))
		if p, err := parse(goja.Undefined(), vm.ToValue(job.Body)); err == nil {
			parsed = p
		} else {
			noJSON = "the answer is not valid JSON: " + firstLine(err.Error())
		}
	} else {
		start := []rune(strings.TrimSpace(job.Body))
		if len(start) > 60 {
			start = append(start[:60], '…')
		}
		noJSON = fmt.Sprintf("the answer is not JSON; it starts with %q", string(start))
	}
	_ = response.Set("json", parsed)
	info := vm.NewObject()
	_ = info.Set("cursor", job.Cursor)
	_ = info.Set("since", job.Since)

	result, err := transform(goja.Undefined(), response, info)
	if err != nil {
		return fail(err)
	}
	stringify, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("stringify"))
	out, err := stringify(goja.Undefined(), result)
	if err != nil {
		return fail(err)
	}
	if goja.IsUndefined(out) || goja.IsNull(out) {
		return scriptResult{Logs: logs, Error: `The script returned nothing; return {"messages": [...], "cursor": "..."}`}
	}
	raw := out.String()
	if len(raw) > maxResponse {
		return scriptResult{Logs: logs, Error: "The script returned more than 4 MB"}
	}
	if !strings.HasPrefix(raw, "{") {
		return scriptResult{Logs: logs, Error: `The script must return an object: {"messages": [...], "cursor": "..."}`}
	}
	return scriptResult{Output: raw, Logs: logs}
}

// capped keeps at most max bytes and fails the write past it, so a runaway child cannot fill Fidus's memory.
type capped struct {
	bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if c.Len()+len(p) > c.max {
		return 0, errors.New("feed: the script wrote too much")
	}
	return c.Buffer.Write(p)
}

func (c *Connector) runner() ([]string, error) {
	if len(c.Runner) > 0 {
		return c.Runner, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("feed: cannot find the binary to run the script: %w", err)
	}
	return []string{exe, RunScriptCommand}, nil
}

func (c *Connector) runScript(ctx context.Context, source string, ex exchange, st state) (answer, error) {
	cmdline, err := c.runner()
	if err != nil {
		return answer{}, err
	}
	headers := map[string]string{}
	for name, values := range ex.header {
		headers[strings.ToLower(name)] = strings.Join(values, ", ")
	}
	job, err := json.Marshal(scriptJob{
		Source: source, Status: ex.status, Headers: headers, Body: strings.ToValidUTF8(string(ex.body), "�"),
		Cursor: st.Cursor, Since: c.sinceFor(st), TimeoutMS: c.timeout().Milliseconds(),
	})
	if err != nil {
		return answer{}, fmt.Errorf("feed: %w", err)
	}
	runCtx, cancel := context.WithTimeout(ctx, c.timeout()+killGrace)
	defer cancel()
	cmd := exec.CommandContext(runCtx, cmdline[0], cmdline[1:]...) //nolint:gosec // the command is this binary or a test's, never owner input
	cmd.Env = []string{"GOTRACEBACK=none"}
	cmd.Stdin = bytes.NewReader(job)
	out := &capped{max: maxResult}
	cmd.Stdout = out
	runErr := cmd.Run()
	var res scriptResult
	if runErr != nil || json.Unmarshal(out.Bytes(), &res) != nil {
		if ctx.Err() != nil {
			return answer{}, ctx.Err()
		}
		return answer{}, connect.Refused(fmt.Sprintf("The script used more than %d MB of memory or crashed, and was stopped", scriptMemory>>20))
	}
	if res.Error != "" {
		return answer{logs: res.Logs}, connect.Refused(res.Error)
	}
	a, err := c.readContract([]byte(res.Output))
	a.logs = res.Logs
	return a, err
}
