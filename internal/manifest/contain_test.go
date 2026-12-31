package manifest

import "testing"

func TestRunnerParams(t *testing.T) {
	const p1 = "($1::pg_catalog.text[])[1]"
	for in, want := range map[string]string{
		`select $1`:                       `select ` + p1,
		`select '$1', "$1", $q$ $1 $q$`:   `select '$1', "$1", $q$ $1 $q$`,
		`select E'it\'s $1', $1`:          `select E'it\'s $1', ` + p1,
		`select name'\', $1`:              `select name'\', ` + p1,
		"select 1 -- $1\n, $1 /* '$1 */ ": "select 1 -- $1\n, " + p1 + " /* '$1 */ ",
	} {
		if got, err := RunnerParams(in); err != nil || got != want {
			t.Errorf("%s\n got %s (%v)\nwant %s", in, got, err, want)
		}
	}
}
