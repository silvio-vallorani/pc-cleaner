package plan

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"pc-cleaner/internal/inventory"
)

// recorder is an Engine that only writes down its calls.
type recorder struct {
	calls []string
	// during, if set, runs at each call.
	during func()
}

func (r *recorder) call(name, path string, skip []string) inventory.Outcome {
	r.calls = append(r.calls, strings.Join(append([]string{name, path}, skip...), " "))
	if r.during != nil {
		r.during()
	}
	return inventory.Outcome{State: inventory.OutcomeDone, Freed: 10}
}

func (r *recorder) Command(_ context.Context, item inventory.Item) string { return item.CleanupCommand }
func (r *recorder) Clean(_ context.Context, item inventory.Item, skip []string) inventory.Outcome {
	return r.call("clean", item.Path, skip)
}
func (r *recorder) Empty(_ context.Context, path string, skip []string) inventory.Outcome {
	return r.call("empty", path, skip)
}
func (r *recorder) Delete(_ context.Context, path string, skip []string) inventory.Outcome {
	return r.call("delete", path, skip)
}

// system answers with what the test says is on the disk now.
type system struct {
	*recorder
	now     map[string]Checked // By path. The others did not change.
	refused map[string]error
	skipped map[string][]string
}

func (s *system) Recheck(_ context.Context, item inventory.Item, skip []string) (Checked, error) {
	s.skipped[item.Path] = skip
	if err := s.refused[item.Path]; err != nil {
		return Checked{}, err
	}
	if checked, ok := s.now[item.Path]; ok {
		return checked, nil
	}
	return Checked{Item: item}, nil
}

const (
	cachePath   = `C:\u\cache`
	residuePath = `C:\u\residue`
	tempPath    = `C:\u\temp`
	repoPath    = `D:\code\Repo`
)

func testItem(path string, change func(*inventory.Item)) inventory.Item {
	item := inventory.Item{Area: inventory.AreaAppData, Path: path, Purpose: "p", Reason: "r", Size: 100, ReadState: inventory.ReadComplete}
	if change != nil {
		change(&item)
	}
	return item
}

func setup(items ...inventory.Item) (*Planner, *system, *inventory.Scan) {
	scan := &inventory.Scan{Format: inventory.CurrentFormat, Date: time.Unix(1, 0), Items: append([]inventory.Item{
		testItem(cachePath, func(i *inventory.Item) { i.KnownCache, i.CleanupCommand = true, "pulisci" }),
		testItem(residuePath, nil),
		testItem(tempPath, func(i *inventory.Item) { i.KeepFolder = true }),
		testItem(repoPath, func(i *inventory.Item) { i.Area = inventory.AreaRepositories }),
	}, items...)}
	s := &system{&recorder{}, map[string]Checked{}, map[string]error{}, map[string][]string{}}
	s.now[repoPath] = Checked{Item: scan.Items[3], Sensitive: true}
	return &Planner{
		Scan: func() (*inventory.Scan, error) { return scan, nil },
		System: func(distribution string) (System, error) {
			if distribution != "" {
				return nil, errors.New("la distribuzione non risponde")
			}
			return s, nil
		},
	}, s, scan
}

func noReport(int, int, string) {}

func prepare(t *testing.T, p *Planner, paths ...string) *inventory.Plan {
	t.Helper()
	scan, _ := p.Scan()
	var ids []inventory.ItemID
	for _, path := range paths {
		id := inventory.ItemID{Area: inventory.AreaAppData, Path: path}
		for _, item := range scan.Items {
			if item.Path == path {
				id = item.ID()
			}
		}
		ids = append(ids, id)
	}
	plan, err := p.Prepare(context.Background(), ids, noReport)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func refusals(plan *inventory.Plan) map[string]string {
	found := map[string]string{}
	for _, refusal := range plan.Refused {
		found[refusal.Path] = refusal.Reason
	}
	return found
}

func written(plan *inventory.Plan) []inventory.WrittenName {
	var names []inventory.WrittenName
	for _, item := range plan.Items {
		if item.RequiredName != "" {
			names = append(names, inventory.WrittenName{ItemID: item.ItemID, Name: item.RequiredName})
		}
	}
	return names
}

func TestPrepareAndExecute(t *testing.T) {
	p, s, _ := setup()
	plan := prepare(t, p, cachePath, residuePath, tempPath, repoPath, cachePath)
	if len(plan.Items) != 4 || len(plan.Refused) != 0 || len(s.calls) != 0 {
		t.Fatalf("plan %+v, calls %q", plan, s.calls)
	}
	byPath := map[string]inventory.PlanItem{}
	for _, item := range plan.Items {
		byPath[item.Path] = item
	}
	contents := []inventory.Confirmation{inventory.ConfirmSelection, inventory.ConfirmContents}
	for path, want := range map[string]struct {
		command, name string
		confirmations []inventory.Confirmation
	}{
		cachePath:   {"pulisci", "", []inventory.Confirmation{inventory.ConfirmSelection, inventory.ConfirmSummary}},
		residuePath: {"", "", contents},
		tempPath:    {"", "", contents},
		repoPath:    {"", "Repo", append(contents, inventory.ConfirmName)},
	} {
		got := byPath[path]
		if got.Command != want.command || got.RequiredName != want.name || !reflect.DeepEqual(got.Confirmations, want.confirmations) {
			t.Errorf("%s: %+v, want %+v", path, got, want)
		}
	}

	result, err := p.Execute(context.Background(), plan.Code, written(plan), noReport)
	if err != nil || len(result.Outcomes) != 4 || result.Freed != 40 {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	slices.Sort(s.calls)
	if want := []string{"clean " + cachePath, "delete " + residuePath, "delete " + repoPath, "empty " + tempPath}; !slices.Equal(s.calls, want) {
		t.Errorf("calls = %q, want %q", s.calls, want)
	}
	for _, outcome := range result.Outcomes {
		if outcome.Path == "" || outcome.Action != byPath[outcome.Path].Action || outcome.State != inventory.OutcomeDone {
			t.Errorf("outcome %+v", outcome)
		}
	}
}

func TestPrepareRefuses(t *testing.T) {
	inside := func(path, inner string) string { return path + `\` + inner }
	p, s, scan := setup(
		testItem(`C:\u\blocked`, func(i *inventory.Item) { i.BlockReasons = []string{"Contiene modifiche"} }),
		testItem(`C:\u\unknown`, func(i *inventory.Item) { i.Purpose = "" }),
		testItem(`C:\u\installed`, func(i *inventory.Item) { i.Reason = "" }),
		testItem(`/home/p/r`, func(i *inventory.Item) { i.Distribution = "Prova" }),
		testItem(`C:\u\outer`, nil),
		testItem(inside(`C:\u\outer`, "a"), func(i *inventory.Item) { i.Reason = "" }),
		testItem(`C:\u\linked`, nil),
		testItem(`C:\u\reinstalled`, nil),
		testItem(`C:\u\partial`, nil),
		testItem(`C:\u\gone`, nil),
		testItem(`C:\u\system`, nil),
	)
	scan.Links = []inventory.Link{{Path: `C:\l`, Target: `C:\u\linked\a`}}
	s.now[`C:\u\reinstalled`] = Checked{Item: testItem(`C:\u\reinstalled`, func(i *inventory.Item) { i.Reason = "" })}
	s.now[`C:\u\partial`] = Checked{Item: testItem(`C:\u\partial`, func(i *inventory.Item) { i.ReadState = inventory.ReadPartial })}
	s.now[`C:\u\system`] = Checked{Item: testItem(`C:\u\system`, nil), Skip: []string{`C:\u\system\x`}}
	s.refused[`C:\u\gone`] = errors.New("non esiste più")

	want := map[string]string{
		`C:\invented`:      "ultima scansione",
		`C:\u\blocked`:     "Contiene modifiche",
		`C:\u\unknown`:     "Non è una proposta",
		`C:\u\installed`:   "Non è una proposta",
		`/home/p/r`:        "La distribuzione non risponde.",
		`C:\u\outer`:       "non si può selezionare",
		`C:\u\linked`:      "tramite un collegamento",
		`C:\u\reinstalled`: "Non è più una proposta",
		`C:\u\partial`:     "per intero",
		`C:\u\gone`:        "Non esiste più.",
		`C:\u\system`:      "non va toccato",
	}
	paths := []string{residuePath}
	for path := range want {
		paths = append(paths, path)
	}
	plan := prepare(t, p, paths...)
	got := refusals(plan)
	for path, reason := range want {
		if !strings.Contains(got[path], reason) {
			t.Errorf("%s: %q, want %q", path, got[path], reason)
		}
	}
	// One that is refused does not stop the others.
	if len(got) != len(want) || len(plan.Items) != 1 || plan.Items[0].Path != residuePath {
		t.Errorf("items %+v, refused %q", plan.Items, got)
	}

	// The area and the distribution are part of the identifier.
	other, err := p.Prepare(context.Background(), []inventory.ItemID{{Area: inventory.AreaPython, Path: residuePath}}, noReport)
	if err != nil || len(other.Items) != 0 || len(other.Refused) != 1 {
		t.Errorf("wrong area: %+v, %v", other, err)
	}

	scan.Format--
	if _, err := p.Prepare(context.Background(), []inventory.ItemID{{Area: inventory.AreaAppData, Path: residuePath}}, noReport); err == nil {
		t.Error("an old scan allows the actions")
	}
}

func TestExecuteNeedsTheConfirmations(t *testing.T) {
	for name, tt := range map[string]struct {
		code  func(code string) string
		names func(names []inventory.WrittenName) []inventory.WrittenName
		later time.Duration
		scan  bool // A new scan in the meantime.
	}{
		"invented code": {code: func(string) string { return "x" }},
		"empty code":    {code: func(string) string { return "" }},
		"expired":       {later: validity},
		"no name":       {names: func([]inventory.WrittenName) []inventory.WrittenName { return nil }},
		"wrong name": {names: func(n []inventory.WrittenName) []inventory.WrittenName {
			n[0].Name = "repo"
			return n
		}},
		"name of another item": {names: func(n []inventory.WrittenName) []inventory.WrittenName {
			n[0].Path = residuePath
			return n
		}},
		"new scan": {scan: true},
	} {
		t.Run(name, func(t *testing.T) {
			p, s, scan := setup()
			now := time.Unix(1000, 0)
			p.now = func() time.Time { return now }
			plan := prepare(t, p, residuePath, repoPath)
			code, names := plan.Code, written(plan)
			if tt.code != nil {
				code = tt.code(code)
			}
			if tt.names != nil {
				names = tt.names(names)
			}
			now = now.Add(tt.later)
			if tt.scan {
				scan.Date = scan.Date.Add(time.Second)
			}
			if result, err := p.Execute(context.Background(), code, names, noReport); err == nil || len(s.calls) != 0 {
				t.Errorf("Execute() = %+v, %v; calls %q", result, err, s.calls)
			}
		})
	}

	p, s, _ := setup()
	old := prepare(t, p, residuePath)
	plan := prepare(t, p, residuePath)
	if _, err := p.Execute(context.Background(), old.Code, nil, noReport); err == nil {
		t.Error("the code of a replaced plan is valid")
	}
	if _, err := p.Execute(context.Background(), plan.Code, nil, noReport); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Execute(context.Background(), plan.Code, nil, noReport); err == nil || len(s.calls) != 1 {
		t.Errorf("a code used twice: %v, calls %q", err, s.calls)
	}
}

func TestChangedAfterThePlan(t *testing.T) {
	changed := func(change func(*inventory.Item)) func(s *system) {
		return func(s *system) { s.now[residuePath] = Checked{Item: testItem(residuePath, change)} }
	}
	for name, change := range map[string]func(s *system){
		"refused now":   func(s *system) { s.refused[residuePath] = errors.New("è bloccata") },
		"reinstalled":   changed(func(i *inventory.Item) { i.Reason = "" }),
		"other content": changed(func(i *inventory.Item) { i.Size++ }),
		"newer file":    changed(func(i *inventory.Item) { i.ModifiedAt = time.Unix(9, 0) }),
		"other drive":   func(s *system) { s.now[residuePath] = Checked{Item: testItem(residuePath, nil), Sensitive: true} },
	} {
		t.Run(name, func(t *testing.T) {
			p, s, _ := setup()
			plan := prepare(t, p, residuePath, cachePath)
			change(s)
			result, err := p.Execute(context.Background(), plan.Code, nil, noReport)
			if err != nil || !slices.Equal(s.calls, []string{"clean " + cachePath}) {
				t.Fatalf("error %v, calls %q", err, s.calls)
			}
			for _, outcome := range result.Outcomes {
				if outcome.Path == residuePath && (outcome.State != inventory.OutcomeNotDone || outcome.Reason == "") {
					t.Errorf("%+v", outcome)
				}
			}
		})
	}
}

func TestOneInsideTheOther(t *testing.T) {
	inner := testItem(residuePath+`\inner`, nil)
	inCache := testItem(cachePath+`\repo`, func(i *inventory.Item) { i.Area = inventory.AreaRepositories })
	p, s, _ := setup(inner, inCache)

	// Both chosen: the inner one first, and the outer one without it.
	plan := prepare(t, p, residuePath, inner.Path)
	if len(plan.Items) != 2 || plan.Items[0].Path != inner.Path || !slices.Equal(s.skipped[residuePath], []string{inner.Path}) {
		t.Errorf("plan %+v, skipped %q", plan, s.skipped)
	}
	// Only the outer one: the person sees what is inside.
	plan = prepare(t, p, residuePath, cachePath)
	if len(s.skipped[residuePath]) != 0 {
		t.Errorf("not counted: %q", s.skipped[residuePath])
	}
	for _, item := range plan.Items {
		if item.Path == residuePath && (len(item.Inner) != 1 || item.Inner[0].Path != inner.Path) {
			t.Errorf("Inner = %+v", item.Inner)
		}
		// Cleaning a cache never deletes a proposal inside it, and then no command runs.
		if item.Path == cachePath && (!slices.Equal(item.Skip, []string{inCache.Path}) || item.Command != "") {
			t.Errorf("cache: %+v", item)
		}
	}
	if _, err := p.Execute(context.Background(), plan.Code, nil, noReport); err != nil || !slices.Contains(s.calls, "clean "+cachePath+" "+inCache.Path) {
		t.Errorf("error %v, calls %q", err, s.calls)
	}
}

func TestCancel(t *testing.T) {
	p, s, _ := setup()
	ctx, cancel := context.WithCancel(context.Background())
	plan := prepare(t, p, residuePath, tempPath)
	s.during = cancel
	result, err := p.Execute(ctx, plan.Code, nil, noReport)
	if err != nil || len(s.calls) != 1 || len(result.Outcomes) != 2 || result.Outcomes[1].State != inventory.OutcomeNotDone {
		t.Errorf("Execute() = %+v, %v; calls %q", result, err, s.calls)
	}
	if plan, err := p.Prepare(ctx, []inventory.ItemID{{Area: inventory.AreaAppData, Path: residuePath}}, noReport); plan != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("Prepare() = %+v, %v", plan, err)
	}
}
