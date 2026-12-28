package bootstrap

import (
	"testing"

	"gin-biz-web-api/job"
)

func TestQueueJobServerSpecsIsolatesOracleExcelImportQueue(t *testing.T) {
	const importQueue = "excel-oracle-import"
	configured := map[string]int{job.DefaultQueueName: 5, importQueue: 2}
	specs := queueJobServerSpecs(configured, 10, false, 2, 4, 2, 1, false, 20)
	if len(specs) != 2 {
		t.Fatalf("server specs = %#v, want separate general and Oracle Excel import workers", specs)
	}
	general, importWorker := specs[0], specs[1]
	if len(general.queues) != 1 || general.queues[job.DefaultQueueName] != 5 || general.concurrency != 10 {
		t.Fatalf("general worker = %#v, want to retain the legacy Excel task queue", general)
	}
	if len(importWorker.queues) != 1 || importWorker.queues[importQueue] != 1 || importWorker.concurrency != 1 {
		t.Fatalf("Oracle Excel import worker = %#v, want only %q with concurrency 1", importWorker, importQueue)
	}
	if configured[importQueue] != 2 {
		t.Fatal("worker setup mutated configured queues")
	}
}

func TestQueueJobServerSpecsOnlyRunsOracleExcelImportOnExcelWorkers(t *testing.T) {
	for _, tt := range []struct {
		name       string
		queues     map[string]int
		wantWorker bool
	}{
		{name: "legacy Excel queue", queues: map[string]int{job.DefaultQueueName: 5}, wantWorker: true},
		{name: "dedicated Excel queue", queues: map[string]int{job.OracleExcelImportQueueName: 1}, wantWorker: true},
		{name: "weather only", queues: map[string]int{job.MallWeatherQueueName: 5}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			specs := queueJobServerSpecs(tt.queues, 10, false, 2, 4, 2, 1, true, 1)
			consumesImport := false
			for _, spec := range specs {
				consumesImport = consumesImport || spec.queues[job.OracleExcelImportQueueName] > 0
			}
			if consumesImport != tt.wantWorker {
				t.Fatalf("Oracle Excel worker enabled = %t, want %t", consumesImport, tt.wantWorker)
			}
		})
	}
}
