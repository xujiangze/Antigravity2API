package service

import (
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
	"github.com/Mag1cFall/Antigravity2API/internal/auth"
	"github.com/Mag1cFall/Antigravity2API/internal/balancer"
	"github.com/Mag1cFall/Antigravity2API/internal/config"
)

func TestGeminiModelRequiresExactAccessAndExplicitTier(t *testing.T) {
	cfg := config.Default()
	cfg.ModelMapping = []config.ModelAlias{{Alias: "alias", Model: "flash-high"}}
	cfg.ModelAccounts = map[string][]string{"flash": {"a"}}
	cfg.HideModels = []string{"hidden"}
	s := &Service{pool: balancer.New(1), live: new(atomic.Pointer[config.Config])}
	s.live.Store(&cfg)
	for _, id := range []string{"a", "b"} {
		s.pool.Set(id, []antigravity.CatalogModel{{ID: "flash-high", DisplayName: "Flash (High)", Agent: true}, {ID: "hidden"}, {ID: "claude"}})
	}
	ctx := antigravity.WithGeminiPassthrough(t.Context())
	models, err := s.ModelsFor(ctx, "", []string{"b"})
	if err != nil || len(models) != 1 || models[0].ID != "claude" || slices.Contains(models[0].Methods, "createCachedContent") {
		t.Fatalf("unexpected visible models: %+v, %v", models, err)
	}
	for _, tc := range []struct{ name, account, effort, want string }{
		{"flash-high", "a", "", "flash-high"}, {"flash", "a", "high", "flash-high"}, {"flash", "a", "", ""}, {"flash", "a", "medium", ""},
		{"flash-high", "b", "", ""}, {"alias", "a", "", ""}, {"hidden", "a", "", ""}, {"flash-latest", "a", "high", ""}, {"claude", "b", "", "claude"},
	} {
		req := antigravity.GenerateRequest{Model: tc.name, AccountID: tc.account, Gemini: &antigravity.GeminiPayload{}, Config: antigravity.GenerationConfig{ReasoningEffort: tc.effort}}
		m, err := s.geminiModel(req)
		if m.ID != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("%+v got %s err=%v", tc, m.ID, err)
		}
	}
}

func TestGeminiContinuationCannotMoveToAnotherAccount(t *testing.T) {
	store, err := auth.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{store: store, pool: balancer.New(1), live: new(atomic.Pointer[config.Config])}
	cfg := config.Default()
	s.live.Store(&cfg)
	for _, id := range []string{"a", "b"} {
		if err := store.Save(&auth.Account{ID: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		s.pool.Set(id, []antigravity.CatalogModel{{ID: "flash"}})
	}
	req := antigravity.GenerateRequest{Model: "flash", Session: "one", Gemini: &antigravity.GeminiPayload{ContinuationToken: "opaque"}}
	s.pool.Bind(continuationKey(req, "opaque"), "a", time.Now())
	s.pool.Limit("a", "flash", time.Now().Add(time.Hour))
	for _, tc := range []struct {
		session, pin string
		want         int
	}{{"one", "", 429}, {"one", "b", 400}, {"other", "", 400}} {
		req.Session, req.AccountID = tc.session, tc.pin
		_, err := s.passthrough(antigravity.WithGeminiPassthrough(t.Context()), req, nil)
		if e, ok := err.(interface{ HTTPStatus() int }); !ok || e.HTTPStatus() != tc.want {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	req.Session, req.AccountID, req.Accounts = "one", "", []string{"b"}
	if _, err := s.passthrough(t.Context(), req, nil); err == nil || err.(*Error).Status != http.StatusForbidden {
		t.Fatalf("account scope lost: %v", err)
	}
}
