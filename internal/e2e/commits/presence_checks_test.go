//go:build integration

package commits_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/testutil"
)

type tabEditor struct {
	User actorRef `json:"user"`
	Tab  string   `json:"tab"`
	Open string   `json:"open"`
}

// impl-notes「US5 后端」(h): every tab is one entry and only the reporting tab is left out, so the same user's
// other tab is listed.
func TestPresenceListsTheSameUsersOtherTab(t *testing.T) {
	t.Parallel()
	f := startPresence(t)
	put := func(tab, open string) []tabEditor {
		t.Helper()
		return testutil.Do[struct {
			Editors []tabEditor `json:"editors"`
		}](t, f.Owner, http.MethodPut, f.path("blueprint-presence"), presenceReport{Tab: tab, Open: open, Dirty: []string{}}, http.StatusOK).Editors
	}
	owner := actorRef{TelegramID: ownerID, DisplayName: new("User 10")}

	testutil.Eq(t, "first tab alone", put("tab1", "main"), []tabEditor{})
	testutil.Eq(t, "second tab sees the first", put("tab2", "kad01"), []tabEditor{{owner, "tab1", "main"}})
	testutil.Eq(t, "first tab sees the second", put("tab1", "main"), []tabEditor{{owner, "tab2", "kad01"}})
}

// impl-notes「US5 后端」: tab is ^[A-Za-z0-9_-]{1,32}$, dirty at most 1001 blueprint keys; a bad report is a
// 422 at that field and is not recorded. Control: a 32-character tab with 1001 keys is taken.
func TestPresenceRejectsABadReport(t *testing.T) {
	t.Parallel()
	f := startPresence(t)
	keys := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("k%d", i)
		}
		return out
	}
	cases := []struct {
		name string
		body presenceReport
		loc  string
	}{
		{"tab with a space", presenceReport{Tab: "tab 1", Open: "main", Dirty: []string{}}, "body.tab"},
		{"33-character tab", presenceReport{Tab: strings.Repeat("t", 33), Open: "main", Dirty: []string{}}, "body.tab"},
		{"empty tab", presenceReport{Tab: "", Open: "main", Dirty: []string{}}, "body.tab"},
		{"1002 dirty keys", presenceReport{Tab: "tab1", Open: "main", Dirty: keys(1002)}, "body.dirty"},
		{"bad dirty key", presenceReport{Tab: "tab1", Open: "main", Dirty: []string{"main", "bad key"}}, "body.dirty"},
	}
	for _, c := range cases {
		var e errorBody
		f.Owner.Put(t, f.path("blueprint-presence"), c.body).MustStatus(t, http.StatusUnprocessableEntity).JSON(t, &e)
		locs := []string{}
		for _, d := range e.Errors {
			locs = append(locs, d.Location)
		}
		testutil.Eq(t, c.name+": error locations", locs, []string{c.loc})
	}

	f.Owner.Put(t, f.path("blueprint-presence"), presenceReport{Tab: strings.Repeat("t", 32), Open: "main", Dirty: keys(1001)}).
		MustStatus(t, http.StatusOK)
	got := testutil.Do[struct {
		Editors []tabEditor `json:"editors"`
	}](t, f.Admin, http.MethodPut, f.path("blueprint-presence"), presenceReport{Tab: "admintab", Open: "main", Dirty: []string{}}, http.StatusOK).Editors
	testutil.Eq(t, "what the admin sees", got, []tabEditor{{actorRef{TelegramID: ownerID, DisplayName: new("User 10")}, strings.Repeat("t", 32), "main"}})
}
