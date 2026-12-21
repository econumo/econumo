package currency

import "context"

func (u *RateUpdater) UpdateOnceForTest(ctx context.Context) { u.updateOnce(ctx) }
