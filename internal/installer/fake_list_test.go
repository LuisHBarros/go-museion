package installer

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"text/template"
)

// psRow is what a template of docker ps can show of a container.
type psRow struct {
	ID, Names, Image, State, Status, Labels string

	labels map[string]string
}

// Label is .Label of the template.
func (r psRow) Label(name string) string { return r.labels[name] }

func (r psRow) matches(filter string) (bool, error) {
	label, isLabel := strings.CutPrefix(filter, "label=")
	if !isLabel {
		return false, errors.New("this docker filters only by label: " + filter)
	}
	name, want, hasValue := strings.Cut(label, "=")
	got, ok := r.labels[name]
	return ok && (!hasValue || got == want), nil
}

func (f fakeContainer) row() psRow {
	status := map[string]string{
		stateRunning: "Up 5 seconds", stateExited: "Exited (0) 5 seconds ago", stateCreated: "Created",
	}[f.state]
	if f.state == stateRunning && f.health != "" {
		status += " (" + strings.Replace(f.health, "starting", "health: starting", 1) + ")"
	}
	oneOff := "False"
	if f.oneOff {
		oneOff = "True"
	}
	name := f.project + "-" + f.service + "-1"
	return psRow{
		ID: "id-of-" + name, Names: name, Image: f.image, State: f.state, Status: status,
		Labels: "com.docker.compose.project=" + f.project + ",com.docker.compose.service=" + f.service +
			",com.docker.compose.oneoff=" + oneOff,
		labels: map[string]string{
			"com.docker.compose.project": f.project, "com.docker.compose.service": f.service, "com.docker.compose.oneoff": oneOff,
		},
	}
}

// list is docker ps.
func (c *fakeContainers) list(args []string) (string, error) {
	if c.onList != nil {
		if err := c.onList(); err != nil {
			return "", err
		}
	}
	question, err := parseList(args)
	if err != nil {
		return "", err
	}
	containers := slices.Clone(c.others)
	for name, container := range c.ours {
		ours := *container
		ours.project, ours.service = c.project, name
		containers = append(containers, ours)
	}
	// Those of compose run come before and after the others: no order tells them apart.
	for _, container := range c.others {
		if container.oneOff {
			containers = append(containers, container)
		}
	}
	var out strings.Builder
	for _, container := range containers {
		if err := question.answer(&out, container.row()); err != nil {
			return "", err
		}
	}
	return out.String(), nil
}

// listQuestion is what the arguments of docker ps ask for.
type listQuestion struct {
	all     bool
	filters []string
	format  *template.Template
}

func parseList(args []string) (q listQuestion, err error) {
	format := ""
	for len(args) > 0 {
		name, value, inline := strings.Cut(args[0], "=")
		args = args[1:]
		if slices.Contains([]string{"-a", "--all", "--no-trunc"}, name) {
			q.all = q.all || name != "--no-trunc"
			continue
		}
		if !inline && len(args) > 0 {
			value, args = args[0], args[1:]
		}
		switch name {
		case "-f", "--filter":
			q.filters = append(q.filters, value)
		case "--format":
			format = value
		default:
			return q, errors.New("unknown flag: " + name)
		}
	}
	q.format, err = listTemplate(format)
	return q, err
}

func listTemplate(format string) (*template.Template, error) {
	if format == "json" {
		format = "{{json .}}"
	}
	toJSON := func(v any) (string, error) {
		data, err := json.Marshal(v)
		return string(data), err
	}
	format = strings.NewReplacer(`\t`, "\t", `\n`, "\n").Replace(format)
	return template.New("").Funcs(template.FuncMap{"json": toJSON}).Parse(format + "\n")
}

func (q listQuestion) answer(w io.Writer, row psRow) error {
	if row.State != stateRunning && !q.all {
		return nil
	}
	for _, filter := range q.filters {
		if ok, err := row.matches(filter); err != nil || !ok {
			return err
		}
	}
	return q.format.Execute(w, row)
}
