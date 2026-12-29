package rollout_test

import (
	"testing"

	"github.com/StarGazer-SI/star-cluster/internal/config"
	"github.com/StarGazer-SI/star-cluster/internal/rollout"
)

func TestSelectStrategyAdaptsToDuckDBBackend(t *testing.T) {
	intent := config.DefaultIntent()
	if got := rollout.SelectStrategy(intent); got != rollout.StrategyBlueGreen {
		t.Fatalf("expected blue_green for default s3_parquet, got %s", got)
	}

	intent.Services.DuckDB.Backend = config.DuckDBLocal
	if got := rollout.SelectStrategy(intent); got != rollout.StrategyDrainAndSwap {
		t.Fatalf("expected drain_and_swap for local DuckDB file lock, got %s", got)
	}

	intent.Services.DuckDB.Backend = config.DuckDBMotherDuck
	if got := rollout.SelectStrategy(intent); got != rollout.StrategyBlueGreen {
		t.Fatalf("expected blue_green for motherduck, got %s", got)
	}
}

func TestNextSlotAlternatesBlueAndGreen(t *testing.T) {
	if rollout.NextSlot("") != "blue" {
		t.Fatal("empty slot should advance to blue")
	}
	if rollout.NextSlot("blue") != "green" {
		t.Fatal("blue should advance to green")
	}
	if rollout.NextSlot("green") != "blue" {
		t.Fatal("green should advance to blue")
	}
}

func TestShouldPullImages(t *testing.T) {
	if !rollout.ShouldPullImages(false, false) {
		t.Fatal("expected online non-build deploy to pull remote images")
	}
	if rollout.ShouldPullImages(true, false) {
		t.Fatal("expected --build deploy to skip remote image pull")
	}
	if rollout.ShouldPullImages(false, true) {
		t.Fatal("expected offline_mode deploy to skip remote image pull")
	}
	if rollout.ShouldPullImages(true, true) {
		t.Fatal("expected offline --build deploy to skip remote image pull")
	}
}

func TestSupersededImageIDs(t *testing.T) {
	stale := rollout.SupersededImageIDs(
		[]string{"sha256:old-api", "sha256:shared-web", "sha256:old-api", ""},
		[]string{"sha256:new-api", "sha256:shared-web"},
	)
	if len(stale) != 1 || stale[0] != "sha256:old-api" {
		t.Fatalf("expected only [sha256:old-api], got %v", stale)
	}
}
