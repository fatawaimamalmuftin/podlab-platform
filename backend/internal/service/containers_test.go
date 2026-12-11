package service

import (
	"errors"
	"testing"
)

func TestValidateContainerID(t *testing.T) {
	if err := validateContainerID("123e4567-e89b-12d3-a456-426614174000"); err != nil {
		t.Fatalf("valid UUID rejected: %v", err)
	}
	for _, id := range []string{"", "container-1", "123e4567e89b12d3a456426614174000", "123e4567-e89b-12d3-a456-42661417400g"} {
		if err := validateContainerID(id); !errors.Is(err, ErrContainerInvalidID) {
			t.Errorf("validateContainerID(%q) error = %v, want ErrContainerInvalidID", id, err)
		}
	}
}

func TestValidateContainerIdempotencyKey(t *testing.T) {
	if err := validateContainerIdempotencyKey("container-create-1"); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	for _, key := range []string{"", " ", string(make([]byte, 129))} {
		if err := validateContainerIdempotencyKey(key); !errors.Is(err, ErrContainerInvalidIdempotencyKey) {
			t.Errorf("validateContainerIdempotencyKey(%q) error = %v", key, err)
		}
	}
}

func TestContainerRequestHashStableAndSensitive(t *testing.T) {
	base := containerRequestHash("user-1", ContainerActionCreate, "", "python-basic")
	if again := containerRequestHash("user-1", ContainerActionCreate, "", "python-basic"); again != base {
		t.Fatal("same request produced a different hash")
	}
	for _, changed := range []string{
		containerRequestHash("user-2", ContainerActionCreate, "", "python-basic"),
		containerRequestHash("user-1", ContainerActionStart, "", "python-basic"),
		containerRequestHash("user-1", ContainerActionCreate, "container-1", ""),
		containerRequestHash("user-1", ContainerActionCreate, "", "go-basic"),
	} {
		if changed == base {
			t.Fatal("changed request produced the same hash")
		}
	}
}

func TestNextContainerState(t *testing.T) {
	cases := []struct {
		action string
		state  string
		want   string
	}{
		{ContainerActionStart, ContainerStateStopped, ContainerStateStarting},
		{ContainerActionStop, ContainerStateRunning, ContainerStateStopping},
		{ContainerActionRemove, ContainerStateStopped, ContainerStateDeleting},
	}
	for _, tc := range cases {
		got, err := nextContainerState(tc.action, tc.state)
		if err != nil || got != tc.want {
			t.Errorf("nextContainerState(%q, %q) = %q, %v; want %q, nil", tc.action, tc.state, got, err, tc.want)
		}
	}
	for _, tc := range []struct{ action, state string }{
		{ContainerActionStart, ContainerStateRunning},
		{ContainerActionStop, ContainerStateStopped},
		{ContainerActionRemove, ContainerStateRunning},
		{ContainerActionRemove, ContainerStateDeleted},
		{"unknown", ContainerStateStopped},
	} {
		if _, err := nextContainerState(tc.action, tc.state); !errors.Is(err, ErrContainerInvalidState) {
			t.Errorf("nextContainerState(%q, %q) error = %v, want ErrContainerInvalidState", tc.action, tc.state, err)
		}
	}
}

func TestContainerServiceRejectsBlankWorkerIDWithoutDatabase(t *testing.T) {
	var svc ContainerServiceImpl
	if _, err := svc.ProcessNextJob(t.Context(), " "); !errors.Is(err, ErrContainerInvalidWorker) {
		t.Fatalf("ProcessNextJob() error = %v, want ErrContainerInvalidWorker", err)
	}
}

func TestContainerServiceListsOnlySafeTemplateFields(t *testing.T) {
	var svc ContainerServiceImpl
	templates := svc.ListTemplates()
	if len(templates) != 3 {
		t.Fatalf("template count = %d, want 3", len(templates))
	}
	for _, template := range templates {
		if template.Code == "" || template.MemoryLimitMB <= 0 || template.PIDsLimit <= 0 {
			t.Errorf("invalid public template metadata: %+v", template)
		}
	}
}
