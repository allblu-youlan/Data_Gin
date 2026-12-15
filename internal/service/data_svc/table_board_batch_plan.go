package data_svc

import (
	"context"
	"errors"
	"slices"
	"time"

	"gin-biz-web-api/internal/reportrepo"
)

type boardBatchRunner func(context.Context, uint, []aggregateRequest, time.Time) ([]map[string]BoardCellResult, error)

type boardQueryChunk struct {
	request aggregateRequest
	groups  []string
	indices map[string][]int
}

// Fuse compatible metrics instead of repeating datasource admission and table
// scans. Keep store chunks and concrete result indices intact for each metric.
func appendBoardAggregateActions(ctx context.Context, actor uint, jobs map[string]*boardJob, asOf time.Time,
	run boardRunner, batch boardBatchRunner, actions map[uint][]boardAction, put func(int, BoardCellResult)) {
	apply := func(chunk boardQueryChunk, results map[string]BoardCellResult, err error) {
		for _, group := range chunk.groups {
			value := results[group]
			if err != nil {
				value = BoardCellResult{Status: "error", Message: safeBoardMessage(err)}
			}
			for _, i := range chunk.indices[group] {
				put(i, value)
			}
		}
	}
	runSingle := func(chunk boardQueryChunk) {
		results, err := run(ctx, actor, chunk.request, asOf)
		apply(chunk, results, err)
	}
	addSingle := func(chunk boardQueryChunk) {
		ds := chunk.request.metric.DatasourceID
		actions[ds] = append(actions[ds], func() { runSingle(chunk) })
	}
	keys := make([]string, 0, len(jobs))
	for key := range jobs {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	buckets := map[string][]boardQueryChunk{}
	for _, key := range keys {
		job := jobs[key]
		groups := job.request.groupValues
		if len(groups) == 0 {
			groups = []string{""}
		}
		for part := range slices.Chunk(groups, 500) {
			r := job.request
			if r.groupField != "" {
				r.groupValues = part
			}
			chunk := boardQueryChunk{request: r, groups: part, indices: job.indices}
			shape, eligible := boardAggregateBatchShape(r)
			if batch == nil || !eligible {
				addSingle(chunk)
				continue
			}
			buckets[shape] = append(buckets[shape], chunk)
		}
	}
	for _, chunks := range buckets {
		for part := range slices.Chunk(chunks, maxBoardBatchMetrics) {
			if len(part) == 1 {
				addSingle(part[0])
				continue
			}
			ds := part[0].request.metric.DatasourceID
			actions[ds] = append(actions[ds], func() {
				if err := ctx.Err(); err != nil {
					for _, chunk := range part {
						apply(chunk, nil, err)
					}
					return
				}
				requests := make([]aggregateRequest, len(part))
				for i, chunk := range part {
					requests[i] = chunk.request
				}
				results, err := batch(ctx, actor, requests, asOf)
				if err != nil || len(results) != len(part) {
					if ctx.Err() != nil || errors.Is(err, reportrepo.ErrReportRunBusy) {
						if ctx.Err() != nil {
							err = ctx.Err()
						}
						for _, chunk := range part {
							apply(chunk, nil, err)
						}
						return
					}
					// Preserve successful sibling metrics when a field or one
					// aggregate is rejected; the original runner isolates errors.
					for _, chunk := range part {
						runSingle(chunk)
					}
					return
				}
				for i, chunk := range part {
					apply(chunk, results[i], nil)
				}
			})
		}
	}
}
