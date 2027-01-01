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

func TestProjectRefreshOrderRapid(test *testing.T) {
	rapid.Check(test, func(trial *rapid.T) {
		count := rapid.IntRange(1, 15).Draw(trial, "projects")
		limit := rapid.IntRange(0, count+1).Draw(trial, "limit")
		projects := make([]*Project, count)
		asked := 0
		var oldest *Project
		var longestWait int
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
			if project.RefreshAsked {
				asked++
			} else if wait > longestWait {
				oldest, longestWait = project, wait
			}
		}
		reversed := slices.Clone(projects)
		slices.Reverse(reversed)
		orderProjectRefreshes(projects, limit)
		orderProjectRefreshes(reversed, limit)
		if !slices.Equal(projects, reversed) {
			trial.Fatal("order depends on store iteration")
		}
		reserve := limit >= 2 && limit < count && asked < limit
		if reserve && !slices.Contains(projects[:limit], oldest) {
			trial.Fatalf("oldest automatic project %s missed a slot", oldest.Slug)
		}
		seen := make(map[*Project]bool, count)
		for index, project := range projects {
			if seen[project] {
				trial.Fatalf("duplicate project %s", project.Slug)
			}
			seen[project] = true
			if project.RefreshAsked != (index < asked) {
				trial.Fatal("automatic refresh overtook an explicit request")
			}
		}
		if reserve && projects[limit-1] == oldest {
			projects = slices.Delete(projects, limit-1, limit)
		}
		for index := 1; index < len(projects); index++ {
			if index != asked && projects[index].Relevance > projects[index-1].Relevance {
				trial.Fatal("relevance order changed outside the reserved slot")
			}
		}
	})
}
