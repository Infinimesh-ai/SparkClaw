package browser

import (
	"strings"
	"testing"
)

func TestBrowserControlAcceptsFollowsRoleAndOptionList(t *testing.T) {
	for _, test := range []struct {
		role    string
		options int
		want    string
	}{
		{"textbox", 0, "type,click"},
		{"searchbox", 0, "type,click"},
		{"combobox", 0, "type,click"},    // editable autocomplete field
		{"combobox", 12, "select,click"}, // native <select>
		{"listbox", 3, "select,click"},
		{"listbox", 0, "click"},
		{"button", 0, "click"},
		{"link", 0, "click"},
	} {
		if got := strings.Join(BrowserControlAccepts(test.role, test.options), ","); got != test.want {
			t.Fatalf("%s with %d options accepts %q, want %q", test.role, test.options, got, test.want)
		}
	}
}
