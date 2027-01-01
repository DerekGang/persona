package kb

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func refreshQueueFixture(test *testing.T, start time.Time, projects []Project) (*Engine, *pacingClock, *pacingModel) {
	test.Helper()
	clock := &pacingClock{now: start}
	model := &pacingModel{}
	engine := pacingEngine(test, test.TempDir(), clock, model, DefaultPacing())
	for _, project := range projects {
		project.Name, project.Kind, project.Status, project.Dirty = project.Slug, "long", "active", true
		if err := engine.Store.PutProject(&project); err != nil {
			test.Fatal(err)
		}
	}
	return engine, clock, model
}

func TestRefreshProjectsMakesProgressUnderSustainedLoad(test *testing.T) {
	start := pacingStart()
	engine, clock, model := refreshQueueFixture(test, start, []Project{
		{Slug: "busy-a", RewrittenAt: start.Add(-5 * time.Hour), Tagging: Tagging{Relevance: 95}},
		{Slug: "busy-b", RewrittenAt: start.Add(-5 * time.Hour), Tagging: Tagging{Relevance: 95}},
		{Slug: "busy-c", RewrittenAt: start.Add(-5 * time.Hour), Tagging: Tagging{Relevance: 95}},
		{Slug: "new", Created: start.Add(-24 * time.Hour)},
		{Slug: "stale", RewrittenAt: start.Add(-72 * time.Hour), Tagging: Tagging{Relevance: 40}},
	})
	for round, expected := range []string{"stale", "new"} {
		if got := engine.RefreshProjects(test.Context(), 3); got != 3 {
			test.Fatalf("round %d refreshed %d projects, want 3", round, got)
		}
		if project := mustProject(test, engine, expected); project.Dirty || !project.RewrittenAt.Equal(clock.now) {
			test.Fatalf("round %d did not refresh %s", round, expected)
		}
		if round == 0 {
			clock.advance(4 * time.Hour)
			for _, slug := range []string{"busy-a", "busy-b", "busy-c"} {
				markNews(test, engine, slug, "second round")
			}
		}
	}
	if _, calls, _, _ := model.counts(); calls != 6 {
		test.Fatalf("got %d model calls, want exactly 6", calls)
	}
}

func TestRefreshProjectsReservesOnlyDueAutomaticWork(test *testing.T) {
	start := pacingStart()
	engine, _, _ := refreshQueueFixture(test, start, []Project{
		{Slug: "asked", RefreshAsked: true, RewrittenAt: start},
		{Slug: "cooling", RewrittenAt: start, Tagging: Tagging{Relevance: 100}},
		{Slug: "retry", Created: start.Add(-72 * time.Hour)},
		{Slug: "popular", Created: start, Tagging: Tagging{Relevance: 95}},
		{Slug: "waiting", Created: start.Add(-24 * time.Hour)},
	})
	engine.retries().projects.fail("retry", "")
	if got := engine.RefreshProjects(test.Context(), 2); got != 2 {
		test.Fatalf("refreshed %d projects, want 2", got)
	}
	for _, slug := range []string{"asked", "waiting", "cooling", "retry", "popular"} {
		wantDirty := slug != "asked" && slug != "waiting"
		if mustProject(test, engine, slug).Dirty != wantDirty {
			test.Errorf("%s: want dirty=%t", slug, wantDirty)
		}
	}
}

func TestRefreshProjectsSingleCallKeepsRelevance(test *testing.T) {
	start := pacingStart()
	engine, _, _ := refreshQueueFixture(test, start, []Project{
		{Slug: "popular", Created: start, Tagging: Tagging{Relevance: 95}},
		{Slug: "waiting", Created: start.Add(-24 * time.Hour)},
	})
	if engine.RefreshProjects(test.Context(), 1) != 1 || mustProject(test, engine, "popular").Dirty {
		test.Fatal("a single call should still go to the most relevant project")
	}
}

func TestRefreshProjectsKeepsOldestSlotAfterReuse(test *testing.T) {
	start := pacingStart()
	engine, clock, model := refreshQueueFixture(test, start, []Project{
		{Slug: "unchanged", Created: start},
		{Slug: "busy-a", Created: start.Add(48 * time.Hour), Tagging: Tagging{Relevance: 95}},
		{Slug: "busy-b", Created: start.Add(48 * time.Hour), Tagging: Tagging{Relevance: 95}},
		{Slug: "waiting", Created: start.Add(time.Hour)},
	})
	if err := engine.refreshProject(test.Context(), mustProject(test, engine, "unchanged")); err != nil {
		test.Fatal(err)
	}
	clock.advance(72 * time.Hour)
	unchanged := mustProject(test, engine, "unchanged")
	unchanged.markDirty()
	if err := engine.Store.PutProject(unchanged); err != nil {
		test.Fatal(err)
	}
	if got := engine.RefreshProjects(test.Context(), 2); got != 2 {
		test.Fatalf("refreshed %d projects, want 2", got)
	}
	if reused := mustProject(test, engine, "unchanged"); reused.Dirty || !reused.RewrittenAt.Equal(start) {
		test.Fatal("unchanged summary was not reused")
	}
	if mustProject(test, engine, "waiting").Dirty {
		test.Fatal("reusing an unchanged summary displaced the oldest project needing a call")
	}
	if _, calls, _, _ := model.counts(); calls != 3 {
		test.Fatalf("got %d model calls, want one initial and two in the next round", calls)
	}
}

func TestProjectRefreshOrderRapid(test *testing.T) {
	rapid.Check(test, func(trial *rapid.T) {
		count := rapid.IntRange(1, 15).Draw(trial, "projects")
		oldestFirst := rapid.Bool().Draw(trial, "oldest first")
		projects := make([]*Project, count)
		asked := 0
		waits := make(map[*Project]int, count)
		for index := range projects {
			project := &Project{Slug: fmt.Sprintf("project-%02d", index)}
			project.Relevance = rapid.IntRange(0, 3).Draw(trial, "relevance")
			project.RefreshAsked = rapid.Bool().Draw(trial, "asked")
			wait := rapid.IntRange(1, 5).Draw(trial, "days")
			project.Created = time.Date(2026, 12, 20-wait, 0, 0, 0, 0, time.UTC)
			if rapid.Bool().Draw(trial, "rewritten") {
				project.RewrittenAt = project.Created
				project.Created = project.Created.AddDate(0, -1, 0)
			}
			projects[index] = project
			waits[project] = wait
			if project.RefreshAsked {
				asked++
			}
		}
		reversed := slices.Clone(projects)
		slices.Reverse(reversed)
		orderProjectRefreshes(projects, oldestFirst)
		orderProjectRefreshes(reversed, oldestFirst)
		if !slices.Equal(projects, reversed) {
			trial.Fatal("order depends on store iteration")
		}
		for index, project := range projects {
			if project.RefreshAsked != (index < asked) {
				trial.Fatal("automatic refresh overtook an explicit request")
			}
			if index == 0 || index == asked {
				continue
			}
			previous := projects[index-1]
			if !oldestFirst && previous.Relevance != project.Relevance {
				if previous.Relevance < project.Relevance {
					trial.Fatal("lower relevance went first")
				}
				continue
			}
			if waits[previous] < waits[project] || waits[previous] == waits[project] && previous.Slug >= project.Slug {
				trial.Fatal("expected longest wait first, then slug")
			}
		}
	})
}
