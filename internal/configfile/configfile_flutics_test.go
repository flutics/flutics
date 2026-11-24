package configfile

import "testing"

func TestParseFluticsAPIVersion(t *testing.T) {
	_, err := Parse([]byte("apiVersion: flutics/v1\nworkspace: main\n"))
	if err != nil {
		t.Fatal(err)
	}
}