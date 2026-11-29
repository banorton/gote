package shellwords

import (
	"reflect"
	"testing"
)

func TestSplit(t *testing.T) {
	for in, want := range map[string][]string{
		"vi":                                {"vi"},
		"code -w":                           {"code", "-w"},
		`"/Applications/My Ed/vim" -u NONE`: {"/Applications/My Ed/vim", "-u", "NONE"},
		`a\ b c`:                            {"a b", "c"},
		"'x y'":                             {"x y"},
	} {
		got, err := Split(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "  ", `"open`} {
		if _, err := Split(bad); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
}
