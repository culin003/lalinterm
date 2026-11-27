package snippet

import (
	"reflect"
	"testing"
)

func TestRender(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		values  map[string]string
		want    string
		missing []string
	}{
		{
			name:   "substitutes a value",
			body:   "systemctl restart ${service}",
			values: map[string]string{"service": "nginx"},
			want:   "systemctl restart nginx",
		},
		{
			name:    "reports a missing required variable",
			body:    "systemctl restart ${service}",
			values:  map[string]string{},
			want:    "systemctl restart ${service}",
			missing: []string{"service"},
		},
		{
			name:   "uses the fallback when no value is set",
			body:   "tail -n ${lines:-100}",
			values: map[string]string{},
			want:   "tail -n 100",
		},
		{
			name:   "prefers the value over the fallback",
			body:   "tail -n ${lines:-100}",
			values: map[string]string{"lines": "50"},
			want:   "tail -n 50",
		},
		{
			name:    "treats an empty fallback as missing",
			body:    "echo ${name:-}",
			values:  map[string]string{},
			want:    "echo ${name}",
			missing: []string{"name"},
		},
		{
			name:   "escapes a literal dollar sign",
			body:   "echo $$HOME",
			values: map[string]string{},
			want:   "echo $HOME",
		},
		{
			name:   "keeps shell syntax verbatim",
			body:   "echo $HOME $(date)",
			values: map[string]string{},
			want:   "echo $HOME $(date)",
		},
		{
			name:   "keeps invalid variable names verbatim",
			body:   "echo ${bad-name}",
			values: map[string]string{},
			want:   "echo ${bad-name}",
		},
		{
			name:    "deduplicates missing names in first-seen order",
			body:    "${b} ${a} ${b}",
			values:  map[string]string{},
			want:    "${b} ${a} ${b}",
			missing: []string{"b", "a"},
		},
		{
			name:   "fills builtin style variables passed as values",
			body:   "ssh ${user}@${host}",
			values: map[string]string{"user": "root", "host": "web-1"},
			want:   "ssh root@web-1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, missing := Render(tc.body, tc.values)
			if got != tc.want {
				t.Fatalf("Render() text = %q, want %q", got, tc.want)
			}
			if !reflect.DeepEqual(missing, tc.missing) {
				t.Fatalf("Render() missing = %v, want %v", missing, tc.missing)
			}
		})
	}
}
