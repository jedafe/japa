package main

import "testing"

func TestValidateBackfillFlags(t *testing.T) {
	tests := []struct {
		name          string
		batchSize     int
		workers       int
		maxEntities   int
		progressEvery int
		wantErr       bool
	}{
		{name: "defaults", batchSize: defaultBatchSize, workers: defaultWorkers, maxEntities: 0, progressEvery: defaultProgressEvery},
		{name: "bounded smoke run", batchSize: 10, workers: 1, maxEntities: 25, progressEvery: 5},
		{name: "maximum workers", batchSize: 100, workers: maxWorkers, maxEntities: 0, progressEvery: 0},
		{name: "batch too small", batchSize: 0, workers: defaultWorkers, wantErr: true},
		{name: "batch too large", batchSize: 501, workers: defaultWorkers, wantErr: true},
		{name: "workers too small", batchSize: defaultBatchSize, workers: 0, wantErr: true},
		{name: "workers above hard maximum", batchSize: defaultBatchSize, workers: maxWorkers + 1, wantErr: true},
		{name: "negative max entities", batchSize: defaultBatchSize, workers: defaultWorkers, maxEntities: -1, wantErr: true},
		{name: "negative progress interval", batchSize: defaultBatchSize, workers: defaultWorkers, progressEvery: -1, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateBackfillFlags(tt.batchSize, tt.workers, tt.maxEntities, tt.progressEvery)
			if tt.wantErr && err == nil {
				t.Fatal("expected error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
