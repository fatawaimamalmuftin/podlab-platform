package main

import "testing"

func TestWorkerMaxJobs(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    int
		wantErr bool
	}{
		{name: "continuous worker by default", value: "", want: 0},
		{name: "bounded worker", value: "10", want: 10},
		{name: "reject zero", value: "0", wantErr: true},
		{name: "reject values above the limit", value: "101", wantErr: true},
		{name: "reject non-numeric value", value: "many", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := workerMaxJobs(tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("workerMaxJobs(%q) error = %v, wantErr %v", tt.value, err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("workerMaxJobs(%q) = %d, want %d", tt.value, got, tt.want)
			}
		})
	}
}
