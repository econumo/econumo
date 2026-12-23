//go:build enginecompare

package authserver

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// meetingRepo holds each approval back until every other one is also about to
// lock the assistant exclusively, so all of them hold what they locked before.
type meetingRepo struct {
	Repository
	arrived *sync.WaitGroup
}

func (r meetingRepo) LockClient(ctx context.Context, id vo.Id) error {
	r.arrived.Done()
	r.arrived.Wait()
	return r.Repository.LockClient(ctx, id)
}

func TestApproveForApp_TwoUsersOneAssistant_PostgreSQL(t *testing.T) {
	f := newMCPFixture(t)
	if f.db.Engine != "postgresql" {
		t.Skipf("row locks need real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", f.db.Engine)
	}
	f.db.Raw.SetMaxOpenConns(4)
	other := newUser(t, f.db, fixture.User{})
	f.approveChecklists(t, other)
	f.open(t, other, checklistsOrigin)
	assistant := insertGlobalClient(t, f.s, f.s.clock.Now(), claudeCallback)

	users := []vo.Id{f.user, other}
	reqs := make([]model.AuthorizationRequest, len(users))
	for i, u := range users {
		reqs[i] = authReq(assistant.String())
		reqs[i].Resource = checklistsAddress
		res, err := f.s.DescribeAuthorization(ctx, u, reqs[i])
		if err != nil || !res.AppReady {
			t.Fatalf("describe: %+v %v", res, err)
		}
		reqs[i].AppApproval = res.AppApproval
	}
	var arrived sync.WaitGroup
	arrived.Add(len(users))
	f.s.repo = meetingRepo{Repository: f.s.repo, arrived: &arrived}

	bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	errsOut := make([]error, len(users))
	var wg sync.WaitGroup
	for i, u := range users {
		wg.Go(func() { _, errsOut[i] = f.s.ApproveAuthorization(bounded, u, session, true, reqs[i]) })
	}
	wg.Wait()
	for i, u := range users {
		if errsOut[i] != nil || codeCount(t, f.db, u) != 1 {
			t.Errorf("user %d: %v, %d codes", i, errsOut[i], codeCount(t, f.db, u))
		}
	}
}
