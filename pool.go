package main

import (
	"cmp"
	"context"
	"slices"
	"sync"
)

// fanOut runs fn concurrently on each item using at most workers goroutines.
// It returns the results in the order of items, whatever order they finished
// in, and whether the context was cancelled. After a cancellation, items that
// were never started are left out.
func fanOut[In, Out any](ctx context.Context, items []In, workers int, fn func(context.Context, In) Out) ([]Out, bool) {
	if len(items) == 0 {
		return nil, false
	}
	workers = min(workers, len(items))

	type indexed struct {
		index int
		out   Out
	}
	inCh := make(chan int, workers)
	outCh := make(chan indexed, workers)

	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for i := range inCh {
				outCh <- indexed{i, fn(ctx, items[i])}
			}
		}()
	}

	go func() {
		defer close(inCh)
		for i := range items {
			select {
			case inCh <- i:
			case <-ctx.Done():
				return
			}
		}
	}()

	go func() {
		wg.Wait()
		close(outCh)
	}()

	finished := make([]indexed, 0, len(items))
	for r := range outCh {
		finished = append(finished, r)
	}
	slices.SortFunc(finished, func(a, b indexed) int { return cmp.Compare(a.index, b.index) })

	results := make([]Out, len(finished))
	for i, r := range finished {
		results[i] = r.out
	}

	return results, ctx.Err() != nil
}
