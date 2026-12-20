// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package mirror

import (
	"context"
	"testing"

	"github.com/altessa-s/rmctl/internal/port"
)

// notifications is a notifier that replays a fixed list of events and returns.
type notifications []port.Event

// Listen delivers each stored event to on in order and returns nil.
func (events notifications) Listen(_ context.Context, on func(port.Event)) error {
	for _, ev := range events {
		on(ev)
	}

	return nil
}

// TestListenIgnoresScreenshare pins that a ScreenshareMessage service event does not trigger a sync
// pass.
func TestListenIgnoresScreenshare(t *testing.T) {
	t.Parallel()

	e := Engine{notifier: notifications{{Kind: port.EventService, Name: "ScreenshareMessage"}}}
	e.listen(t.Context(), func() { t.Error("screenshare triggered a sync pass") })
}
