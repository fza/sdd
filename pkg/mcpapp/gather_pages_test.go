package mcpapp_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	mcpserver "github.com/networkteam/sdd/pkg/mcpapp"
)

const (
	pagedCandidates = 120
	longEntries     = 4
)

func pagedCandidateID(n int) string {
	return fmt.Sprintf("20260602-10%02d%02d-s-tac-%03d", n/60, n%60, n)
}

func longEntryID(n int) string { return fmt.Sprintf("20260603-%06d-s-tac-l%02d", 100000+n, n) }

func longEntryEnd(n int) string { return fmt.Sprintf("The long entry number %d ends here.", n) }

var pagedCandidateLine = regexp.MustCompile(`20260602-\d{6}-s-tac-\d{3}`)

// writePagedGraph is the fixture graph with enough candidates under one topic
// that a check of them runs past one result, and entries so long that opening
// them together does too.
func writePagedGraph(t *testing.T) string {
	t.Helper()
	graphDir := writeFixtureGraph(t)
	write := func(rel, entry string) {
		path := filepath.Join(graphDir, rel)
		err := os.MkdirAll(filepath.Dir(path), 0755)
		if err != nil {
			t.Fatal(err)
		}
		err = os.WriteFile(path, []byte(entry), 0644)
		if err != nil {
			t.Fatal(err)
		}
	}
	const summary = "summary: Pre-flight verdict oscillation produces contradictory findings across runs."
	for n := range pagedCandidates {
		line := fmt.Sprintf("summary: Gap %d of the paging fixture is a candidate whose brief line runs long enough that a hundred and twenty of them fill more than one gather result.", n)
		write(fmt.Sprintf("2026/06/02-10%02d%02d-s-tac-%03d.md", n/60, n%60, n), strings.Replace(gapEntry, summary, line, 1))
	}
	for n := range longEntries {
		body := strings.Repeat(fmt.Sprintf("Sentence of the long entry number %d, which fills its share of a page.\n\n", n), 120) + longEntryEnd(n) + "\n"
		entry := strings.Replace(gapEntry, summary, fmt.Sprintf("summary: Long entry %d.", n), 1)
		entry = strings.Replace(entry, "testing/fixture", "testing/long", 1)
		write(fmt.Sprintf("2026/06/03-%06d-s-tac-l%02d.md", 100000+n, n), entry+"\n"+body)
	}
	return graphDir
}

func pagedCapture(t *testing.T, cs *mcp.ClientSession, session string) string {
	t.Helper()
	var serve mcpserver.ServeResult
	call(t, cs, "start_procedure", map[string]any{"session": session, "canonical": "capture"}, &serve)
	return serve.Instance
}

func longEntryIDs() []string {
	ids := make([]string, 0, longEntries)
	for n := range longEntries {
		ids = append(ids, longEntryID(n))
	}
	return ids
}

// fullReads lists the entries a tool's logged reads credit as read in full.
func fullReads(t *testing.T, env testEnv, session, tool string) []string {
	t.Helper()
	var ids []string
	for _, event := range readEvents(t, env, session, tool) {
		full, _ := event.Data["full"].([]any)
		for _, id := range full {
			ids = append(ids, id.(string))
		}
	}
	return ids
}

// The page a capture's check announces serves on the next call, which works
// on a session replayed from its log.
func TestGatherServesTheNextPageOfACapturesCheck(t *testing.T) {
	env := newTestServer(t, nil, writePagedGraph(t), "")
	cs := connect(t, env.srv)
	session := openSession(t, cs).Session
	instance := pagedCapture(t, cs, session)

	seen := map[string]int{}
	var served mcpserver.GatherResult
	call(t, cs, "gather", map[string]any{"session": session, "instance": instance, "terms": []string{"paging"}, "topics": []string{"testing/fixture"}}, &served)
	if !strings.Contains(served.Serve, "and page 2;") {
		t.Fatalf("the check should hold lines for page 2:\n%.600s", served.Serve)
	}
	for page := 2; ; page++ {
		for _, id := range pagedCandidateLine.FindAllString(served.Serve, -1) {
			seen[id]++
		}
		if !strings.Contains(served.Serve, fmt.Sprintf("and page %d;", page)) {
			break
		}
		served = mcpserver.GatherResult{}
		call(t, cs, "gather", map[string]any{"session": session, "instance": instance, "page": page}, &served)
	}
	for n := range pagedCandidates {
		if seen[pagedCandidateID(n)] != 1 {
			t.Fatalf("%s appears %d times across the pages, want once", pagedCandidateID(n), seen[pagedCandidateID(n)])
		}
	}
}

// Entries opened by ID past one result serve page by page, in a capture and
// outside one, and count as read in full only once the last page served.
func TestGatherPagesEntriesOpenedByID(t *testing.T) {
	for _, inCapture := range []bool{true, false} {
		t.Run(fmt.Sprintf("inCapture=%t", inCapture), func(t *testing.T) {
			env := newTestServer(t, nil, writePagedGraph(t), "")
			cs := connect(t, env.srv)
			session := openSession(t, cs).Session
			args := func(more map[string]any) map[string]any {
				more["session"] = session
				return more
			}
			if inCapture {
				instance := pagedCapture(t, cs, session)
				args = func(more map[string]any) map[string]any {
					more["session"], more["instance"] = session, instance
					return more
				}
			}

			var served mcpserver.GatherResult
			call(t, cs, "gather", args(map[string]any{"ids": longEntryIDs()}), &served)
			text := served.Serve
			for page := 2; strings.Contains(served.Serve, fmt.Sprintf("and page %d for the next", page)); page++ {
				if read := fullReads(t, env, session, "gather"); len(read) > 0 {
					t.Fatalf("before page %d served no entry should count as read in full, got %v", page, read)
				}
				served = mcpserver.GatherResult{}
				call(t, cs, "gather", args(map[string]any{"page": page}), &served)
				text += served.Serve
			}
			if !strings.Contains(served.Serve, "its last)") {
				t.Fatalf("the entries should run past one result and end on a last page:\n%s", served.Serve)
			}
			if strings.Contains(text, "more lines held") {
				t.Fatalf("a check that lists no candidate should announce no further lines:\n%s", served.Serve)
			}
			for n := range longEntries {
				if !strings.Contains(text, longEntryEnd(n)) {
					t.Fatalf("the pages should carry %s to its end", longEntryID(n))
				}
			}
			read := fullReads(t, env, session, "gather")
			slices.Sort(read)
			if !slices.Equal(read, longEntryIDs()) {
				t.Fatalf("the last page should credit every entry opened once, got %v", read)
			}
		})
	}
}

// An entry opened by the call that runs the check comes in full on the
// check's first page, which renders more than once to fit the result.
func TestGatherServesAnEntryOpenedBesideAPagedCheckInFull(t *testing.T) {
	env := newTestServer(t, nil, writePagedGraph(t), "")
	cs := connect(t, env.srv)
	session := openSession(t, cs).Session
	instance := pagedCapture(t, cs, session)

	var served mcpserver.GatherResult
	call(t, cs, "gather", map[string]any{"session": session, "instance": instance, "ids": []string{longEntryID(0)}, "terms": []string{"paging"}, "topics": []string{"testing/fixture"}}, &served)
	if !strings.Contains(served.Serve, "more lines held") {
		t.Fatalf("the check should hold lines for a later page:\n%.600s", served.Serve)
	}
	if !strings.Contains(served.Serve, longEntryEnd(0)) {
		t.Fatalf("the opened entry should come in full, not as a pointer:\n%.1500s", served.Serve)
	}
	if read := fullReads(t, env, session, "gather"); !slices.Equal(read, []string{longEntryID(0)}) {
		t.Fatalf("the entry served in full should count as read, got %v", read)
	}
}

// Opening entries while a check holds lines loses neither: the opened
// entries' pages serve first, the check's next page after them.
func TestGatherKeepsACheckHeldThroughAPagedOpen(t *testing.T) {
	env := newTestServer(t, nil, writePagedGraph(t), "")
	cs := connect(t, env.srv)
	session := openSession(t, cs).Session
	instance := pagedCapture(t, cs, session)

	var served mcpserver.GatherResult
	call(t, cs, "gather", map[string]any{"session": session, "instance": instance, "terms": []string{"paging"}, "topics": []string{"testing/fixture"}}, &served)
	if !strings.Contains(served.Serve, "and page 2;") {
		t.Fatalf("the check should hold lines for page 2:\n%.600s", served.Serve)
	}
	first := pagedCandidateLine.FindAllString(served.Serve, -1)

	served = mcpserver.GatherResult{}
	call(t, cs, "gather", map[string]any{"session": session, "instance": instance, "ids": longEntryIDs()}, &served)
	for page := 2; strings.Contains(served.Serve, fmt.Sprintf("and page %d for the next", page)); page++ {
		served = mcpserver.GatherResult{}
		call(t, cs, "gather", map[string]any{"session": session, "instance": instance, "ids": longEntryIDs(), "page": page}, &served)
	}
	if !strings.Contains(served.Serve, "its last)") {
		t.Fatalf("the opened entries should end on a last page:\n%s", served.Serve)
	}

	served = mcpserver.GatherResult{}
	call(t, cs, "gather", map[string]any{"session": session, "instance": instance, "page": 2}, &served)
	held := pagedCandidateLine.FindAllString(served.Serve, -1)
	if len(held) == 0 || slices.Contains(first, held[0]) {
		t.Fatalf("the check's page 2 should serve lines its first page held back:\n%.600s", served.Serve)
	}
}

// A check's page serves to its own capture alone: the pages of a gather made
// outside it stand in no one's way, and an ended capture serves none.
func TestGatherServesACheckPageToItsRunningCaptureOnly(t *testing.T) {
	env := newTestServer(t, nil, writePagedGraph(t), "")
	cs := connect(t, env.srv)
	session := openSession(t, cs).Session
	instance := pagedCapture(t, cs, session)
	check := map[string]any{"session": session, "instance": instance, "terms": []string{"paging"}, "topics": []string{"testing/fixture"}}
	pageTwo := map[string]any{"session": session, "instance": instance, "page": 2}

	var served mcpserver.GatherResult
	call(t, cs, "gather", check, &served)
	served = mcpserver.GatherResult{}
	call(t, cs, "gather", map[string]any{"session": session, "ids": longEntryIDs()}, &served)
	if !strings.Contains(served.Serve, "and page 2 for the next") {
		t.Fatalf("the entries opened outside the capture should run past one result:\n%.600s", served.Serve)
	}
	served = mcpserver.GatherResult{}
	call(t, cs, "gather", pageTwo, &served)
	if !pagedCandidateLine.MatchString(served.Serve) || strings.Contains(served.Serve, "long entry number") {
		t.Fatalf("the capture's page should come from its check:\n%.600s", served.Serve)
	}

	call(t, cs, "gather", check, &served)
	callRaw(t, cs, "abandon", map[string]any{"session": session, "instance": instance, "reason": "test teardown"})
	if msg := callExpectError(t, cs, "gather", pageTwo); !strings.Contains(msg, "no graph check of "+instance) {
		t.Fatalf("an ended capture should hold no lines: %s", msg)
	}
}

// openForCapture opens ids inside capture, each page served, so that every
// one counts as read in full.
func openForCapture(t *testing.T, cs *mcp.ClientSession, session, capture string, ids []string) {
	t.Helper()
	var served mcpserver.GatherResult
	call(t, cs, "gather", map[string]any{"session": session, "instance": capture, "ids": ids}, &served)
	for page := 2; strings.Contains(served.Serve, fmt.Sprintf("and page %d for the next", page)); page++ {
		served = mcpserver.GatherResult{}
		call(t, cs, "gather", map[string]any{"session": session, "instance": capture, "page": page}, &served)
	}
}
