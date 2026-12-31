package script

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"go.starlark.net/resolve"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// The language of a script: Starlark, with plan and call beside its own
// functions, and without print and load. This part runs in the script's process.

// inCode is what positions in the script's code are named by.
const inCode = "code"

// options are what the language allows beyond its smallest form: sets, and a
// loop with while, which the limit of steps ends. A function that calls itself
// is an error.
var options = &syntax.FileOptions{Set: true, While: true}

// stop ends a script from inside a function of ours, with what came of it. The
// language has nothing that would catch it.
type stop struct{ Result }

func (s *stop) Error() string { return s.Reason }

func stopped(reason, details string) error { return &stop{failed(reason, details)} }

// run runs a job's code, or reads it.
func run(job Job) (r Result) {
	defer func() {
		if fault := recover(); fault != nil {
			r = failed(ScriptError, "fault: "+clip(fmt.Sprint(fault)))
		}
	}()
	if r, ok := job.fits(); !ok {
		return r
	}
	delete(starlark.Universe, "print") // of this process, which ends with the script
	file, err := options.Parse(inCode, job.Code, 0)
	if err != nil {
		return wrong(err)
	}
	if at := loads(file); at != nil {
		return Result{Reason: ScriptError, Details: "undefined: load", Line: int(at.Line)}
	}
	asks := &asking{job: job}
	names := starlark.StringDict{
		Plan: starlark.NewBuiltin(Plan, asks.ask),
		Call: starlark.NewBuiltin(Call, asks.ask),
	}
	program, err := starlark.FileProgram(file, names.Has)
	if err != nil {
		return wrong(err)
	}
	if job.Check {
		if !defines(file) {
			return failed(ScriptError, "undefined: run")
		}
		return Result{}
	}

	thread := &starlark.Thread{Name: inCode}
	defer func() { r.Steps = min(thread.Steps, mostSteps) }()
	thread.SetMaxExecutionSteps(mostSteps + 1) // it stops at that number, before it is done
	over := false
	thread.OnMaxSteps = func(t *starlark.Thread) {
		over = true
		t.Cancel("steps")
	}
	came := func(err error) Result {
		if over {
			r := wrong(err)
			r.Reason, r.Details = OverLimit, fmt.Sprintf("steps: %d", mostSteps)
			return r
		}
		return wrong(err)
	}
	input, err := valueOf(job.Input)
	if err != nil {
		return failed(ScriptError, "input: "+err.Error())
	}
	globals, err := program.Init(thread, names)
	if err != nil {
		return came(err)
	}
	fn, ok := globals["run"].(starlark.Callable)
	if !ok {
		return failed(ScriptError, "undefined: run")
	}
	is, err := starlark.Call(thread, fn, starlark.Tuple{input}, nil)
	if err != nil {
		return came(err)
	}
	if was := len(job.Asked); !job.Loose && asks.n < was {
		return failed(ScriptError, fmt.Sprintf("asks: %d of %d", asks.n, was)) // it isn't the script it was
	}
	if _, ok := is.(*starlark.Dict); !ok {
		return failed(NotDeclared, "answer: "+is.Type())
	}
	text, err := jsonOf(is, "answer")
	if err != nil {
		return came(err)
	}
	return Result{Answer: text}
}

// loads is where the code loads another, nil where it doesn't.
func loads(file *syntax.File) (at *syntax.Position) {
	syntax.Walk(file, func(n syntax.Node) bool {
		if load, ok := n.(*syntax.LoadStmt); ok && at == nil {
			at = &load.Load
		}
		return at == nil
	})
	return at
}

// defines says that the code gives a value to run on its top level.
func defines(file *syntax.File) (is bool) {
	for _, name := range file.Module.(*resolve.Module).Globals {
		is = is || name.First.Name == "run"
	}
	return is
}

// wrong is what came of an error: what a function of ours stopped with, or the
// script's own, with the innermost line of its code.
func wrong(err error) Result {
	r := failed(ScriptError, "")
	var inside *starlark.EvalError
	if errors.As(err, &inside) {
		r.Details = inside.Msg
		for i := range inside.CallStack {
			if at := inside.CallStack.At(i).Pos; at.Filename() == inCode {
				r.Line = int(at.Line)
				break
			}
		}
	}
	var is *stop
	var list resolve.ErrorList
	var one syntax.Error
	switch {
	case errors.As(err, &is):
		line := r.Line
		r = is.Result
		if r.Ask == nil {
			r.Line = line
		}
	case inside != nil:
	case errors.As(err, &list) && len(list) > 0:
		r.Details, r.Line = list[0].Msg, int(list[0].Pos.Line)
	case errors.As(err, &one):
		r.Details, r.Line = one.Msg, int(one.Pos.Line)
		if strings.HasPrefix(one.Msg, "got newline") && one.Pos.Col == 1 && r.Line > 1 {
			r.Line-- // it was read past the end of the line that lacks something
		}
	default:
		r.Details = err.Error()
	}
	r.Details = clip(r.Details)
	if r.Ask == nil && r.Details == "" {
		r.Details = "error"
	}
	return r
}

// clip is a text of the script as it can be shown and kept.
func clip(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, "\ufffd"), "\x00", "\ufffd")
	if len(s) > mostDetails {
		s = strings.ToValidUTF8(s[:mostDetails], "")
	}
	return s
}

// asking answers what the script asks for: what it asked before with the answer
// it got then, and the first new one by ending it.
type asking struct {
	job  Job
	n    int          // how many it asked
	used map[int]bool // of the job's, where they are answered in any order
}

func (a *asking) ask(_ *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var command string
	params := new(starlark.Dict)
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs, "command", &command, "params?", &params); err != nil {
		return nil, err
	}
	named := false
	for _, c := range a.job.Calls {
		named = named || c == command
	}
	if !named {
		return nil, stopped(NotDeclared, "command: "+command)
	}
	with, err := inputs(params)
	if err != nil {
		return nil, err
	}
	if a.n++; a.n > mostAsks {
		return nil, stopped(OverLimit, fmt.Sprintf("asks: %d", mostAsks))
	}
	is := Ask{Kind: fn.Name(), Command: command, With: with}
	same := func(b Ask) bool {
		return b.Kind == is.Kind && b.Command == is.Command && string(b.With) == string(is.With)
	}
	if a.job.Loose {
		for i, before := range a.job.Asked {
			if !a.used[i] && same(before.Ask) {
				if a.used == nil {
					a.used = map[int]bool{}
				}
				a.used[i] = true
				return a.answer(i)
			}
		}
	} else if a.n <= len(a.job.Asked) {
		if !same(a.job.Asked[a.n-1].Ask) {
			return nil, stopped(ScriptError, fmt.Sprintf("ask %d: different", a.n))
		}
		return a.answer(a.n - 1)
	}
	return nil, &stop{Result{Ask: &is}}
}

func (a *asking) answer(i int) (starlark.Value, error) {
	v, err := valueOf(a.job.Asked[i].Answer)
	if err != nil {
		return nil, stopped(ScriptError, fmt.Sprintf("answer %d: %v", i+1, err))
	}
	return v, nil
}

// inputs are those of an ask: each a text, a number, a yes or no, or a list of
// them, and none empty, as an action's are.
func inputs(params *starlark.Dict) (json.RawMessage, error) {
	for _, item := range params.Items() {
		name, ok := starlark.AsString(item[0])
		if !ok {
			return nil, stopped(NotDeclared, "input: "+item[0].Type())
		}
		list := []starlark.Value{item[1]}
		switch many := item[1].(type) {
		case *starlark.List:
			list = list[:0]
			for i := range many.Len() {
				list = append(list, many.Index(i))
			}
		case starlark.Tuple:
			list = many
		}
		if len(list) == 0 {
			return nil, stopped(ValueMissing, "input: "+name)
		}
		for _, v := range list {
			switch v := v.(type) {
			case starlark.NoneType:
				return nil, stopped(ValueMissing, "input: "+name)
			case starlark.String:
				if v == "" {
					return nil, stopped(ValueMissing, "input: "+name)
				}
			case starlark.Bool, starlark.Int, starlark.Float:
			default:
				return nil, stopped(NotDeclared, "input: "+name)
			}
		}
	}
	return jsonOf(sortedByName(params), "input")
}
