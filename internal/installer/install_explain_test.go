package installer

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

const (
	// composeSaid is a message of compose, which quotes a line of .env.
	composeSaid = `unterminated quoted value "FAKESECRET`
	quietCall   = "compose config --quiet"
)

// explainCase is an answer to the question whether to show what compose says.
type explainCase struct {
	show      bool
	err       error // of the question
	cancelled bool  // want ErrCancelled
}

var explainCases = map[string]explainCase{
	"yes":    {show: true},
	"no":     {},
	"ctrl+c": {err: ErrCancelled, cancelled: true},
}

// check looks at how a run ended whose files compose cannot read.
func (tt explainCase) check(t *testing.T, b *bench, err error) {
	t.Helper()
	if err == nil || errors.Is(err, ErrCancelled) != tt.cancelled {
		t.Fatalf("run = %v", err)
	}
	if !tt.cancelled {
		for _, want := range []string{"cannot read the files", b.dir, "nothing was changed"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("run = %q, want %q in it", err, want)
			}
		}
	}
	if strings.Contains(err.Error(), "FAKESECRET") {
		t.Errorf("the error has the message of compose: %q", err)
	}
	if got := strings.Contains(b.out.String(), "FAKESECRET"); got != tt.show {
		t.Errorf("the message of compose is shown: %v\n%s", got, b.out)
	}
	if got := b.docker.count(quietCall); (got == 1) != tt.show || got > 1 {
		t.Errorf("%d times %q", got, quietCall)
	}
	b.wants(t, "compose up -d", 0, "GET /setup", 0)
}

func TestContinueAsksToShowWhy(t *testing.T) {
	for name, tt := range explainCases {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.existing(t)
			b.docker.errors["compose config"] = errors.New(composeSaid)
			b.ask.showConfig = func() (bool, error) { return tt.show, tt.err }
			err := b.run(t)
			tt.check(t, b, err)
		})
	}
}

func TestUpdateAsksToShowWhy(t *testing.T) {
	for name, tt := range explainCases {
		t.Run(name, func(t *testing.T) {
			b := newUpdateBench(t, "1.2.3", "1.3.0")
			b.docker.errors["compose config"] = errors.New(composeSaid)
			b.questions.showConfig = func() (bool, error) { return tt.show, tt.err }
			before := b.files(t)
			err := b.update(t)
			tt.check(t, b.bench, err)
			if len(b.questions.shown) != 1 || b.questions.shown[0] != b.dir {
				t.Errorf("asked for %q", b.questions.shown)
			}
			b.wantsUntouched(t, before)
		})
	}
}

// Without a message there is no reason to give.
func TestShowWhyWithoutAMessage(t *testing.T) {
	b := newBench(t)
	b.existing(t)
	b.docker.outputs["compose config --format"] = "no JSON"
	b.ask.showConfig = func() (bool, error) { return true, nil }
	err := b.run(t)
	if err == nil || !strings.Contains(err.Error(), "cannot read the files") {
		t.Errorf("run = %v", err)
	}
	if !strings.Contains(b.out.String(), "reported no error") {
		t.Errorf("said:\n%s", b.out)
	}
	b.wants(t, "compose up -d", 0, "GET /setup", 0)
}

// The real questions of update, in accessible mode.
func TestFormAccessibleConfirmShowConfig(t *testing.T) {
	for name, tc := range map[string]struct {
		typed string
		show  bool
		want  error
	}{
		"yes":            {typed: "y\n", show: true},
		"no":             {typed: "n\n"},
		"only Enter":     {typed: "\n"},
		"the input ends": {want: errNoTerminal},
	} {
		t.Run(name, func(t *testing.T) {
			f, out := realForm(strings.NewReader(tc.typed))
			var ask updateQuestions = f
			show, err := ask.confirmShowConfig(t.Context(), "/srv/museion")
			if show != tc.show || !errors.Is(err, tc.want) {
				t.Errorf("confirmShowConfig = %v, %v", show, err)
			}
			for _, text := range []string{"docker compose config --quiet", "/srv/museion", "password"} {
				if !strings.Contains(out.String(), text) {
					t.Errorf("%q is not read out:\n%s", text, out)
				}
			}
		})
	}
}

// Ctrl+C cancels the context.
func TestFormAccessibleConfirmShowConfigLeft(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f, _ := realForm(strings.NewReader("y\n"))
	if show, err := f.confirmShowConfig(ctx, "/srv/museion"); show || !errors.Is(err, ErrCancelled) {
		t.Errorf("confirmShowConfig = %v, %v", show, err)
	}
}

// In the wizard the question comes after the folder, and what compose said stays on the
// terminal once the wizard is gone.
func TestWizardAsksToShowWhy(t *testing.T) {
	for name, tc := range map[string]struct {
		do    func(p *pilot)
		shown bool
		want  error
	}{
		"yes":    {do: func(p *pilot) { p.click(id(idYes, 0)); through(p) }, shown: true, want: errConfig},
		"no":     {do: through, want: errConfig},
		"ctrl+c": {do: func(p *pilot) { p.key('c', tea.ModCtrl); p.key('y', 0) }, want: ErrCancelled},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			t.Setenv("HOME", filepath.Dir(b.dir))
			b.existing(t)
			b.docker.errors["compose config"] = errors.New(composeSaid)
			p := newPilot(t, 100, 30)
			screen := &relay{send: func(m tea.Msg) { p.send(m) }}
			b.in.ask, b.in.out = p.wizardForm(), screen
			p.plan = []visit{{"Installation folder", enter}, {"to see why?", func(p *pilot) {
				// The folder cannot be changed any more.
				if strings.Contains(p.view(), "← Back") {
					t.Errorf("there is a way back:\n%s", p.view())
				}
				tc.do(p)
			}}}

			err := b.in.run(t.Context())

			if !errors.Is(err, tc.want) {
				t.Errorf("run = %v, want %v", err, tc.want)
			}
			left := &bytes.Buffer{}
			screen.leave(newPrinter(left), err)
			if got := strings.Contains(left.String(), "FAKESECRET"); got != tc.shown {
				t.Errorf("the message of compose stays: %v\n%s", got, left)
			}
		})
	}
}
