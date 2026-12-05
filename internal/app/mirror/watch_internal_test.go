// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package mirror

import (
	"context"
	"testing"

	"github.com/altessa-s/rmctl/internal/port"
)

type notifications []port.Event

func (events notifications) Listen(_ context.Context, on func(port.Event)) error {
	for _, ev := range events {
		on(ev)
	}
	return nil
}

func TestListenIgnoresScreenshare(t *testing.T) {
	t.Parallel()
	e := Engine{notifier: notifications{{Kind: port.EventService, Name: "ScreenshareMessage"}}}
	e.listen(t.Context(), func() { t.Error("screenshare triggered a sync pass") })
}
