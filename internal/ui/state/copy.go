package state

import (
	"context"
	"sort"
	"time"

	"lightdesk/internal/server"
	"lightdesk/internal/ui/copyqueue"
)

func (a *Browser) CanQueueCopy() bool {
	return !a.SystemPhotos.Active && !a.Picking && !a.Stopping && (a.Task == "" || a.CopyQueue != nil)
}

func (a *Browser) CopySelected() {
	if !a.CanQueueCopy() || len(a.Selected) == 0 {
		return
	}
	chosen := make([]int, 0, len(a.Selected))
	for i := range a.Selected {
		chosen = append(chosen, i)
	}
	sort.Slice(chosen, func(i, j int) bool { return a.Selected[chosen[i]] < a.Selected[chosen[j]] })
	items := make([]copyqueue.Item, 0, len(chosen))
	for _, i := range chosen {
		p := a.Photos[i]
		items = append(items, copyqueue.Item{ID: p.ID, Size: p.Size})
	}
	a.queueCopy(items, a.ByDate)
}

func (a *Browser) ExportDates(dates map[string]bool) {
	if !a.CanQueueCopy() {
		return
	}
	var items []copyqueue.Item
	for _, p := range a.Photos {
		if dates[p.Date] {
			items = append(items, copyqueue.Item{ID: p.ID, Size: p.Size})
		}
	}
	a.queueCopy(items, true)
}

func (a *Browser) queueCopy(items []copyqueue.Item, byDate bool) {
	if !a.CanQueueCopy() || len(items) == 0 {
		return
	}
	if a.Destination == "" {
		a.PickFolder(false, func() { a.queueCopy(items, byDate) })
		return
	}
	q := a.CopyQueue
	if q == nil {
		ctx, cancel := context.WithCancel(a.Ctx)
		q = copyqueue.New(ctx, a.Destination, time.Now())
		a.Task, a.cancel, a.Stopping = CopyTask, cancel, false
		a.CopyQueue, a.CopyResult, a.Status = q, "", ""
	}
	if q.Enqueue(items, byDate) {
		a.startCopyBatch(q)
	}
}

func (a *Browser) startCopyBatch(q *copyqueue.Queue) {
	batch, ok := q.NextBatch()
	if !ok {
		return
	}
	a.Jobs.Go(func() {
		var last time.Time
		result, err := a.Lib.Copy(q.Ctx, batch.IDs, q.Destination, batch.ByDate, func(p server.Progress) {
			if now := time.Now(); now.Sub(last) >= 120*time.Millisecond {
				last = now
				a.Update(func() {
					q.Progress = p
					q.RecordSpeedSample(now, q.Result.Transferred+p.Transferred)
				})
			}
		})
		finished := time.Now()
		a.Update(func() {
			q.SettleBatch(batch, result, finished)
			if !q.Result.Cancelled && err == nil && q.HasPending() {
				a.startCopyBatch(q)
				return
			}
			a.finishCopy(q, err)
		})
	})
}

func (a *Browser) finishCopy(q *copyqueue.Queue, err error) {
	a.cancel()
	a.Task, a.cancel, a.Stopping, a.CopyQueue = "", nil, false, nil
	a.Status, a.CopyResult = q.Summary(err)
}
