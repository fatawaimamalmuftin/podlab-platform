package containerruntime

import (
	"context"
	"errors"
	"testing"
)

func TestTemplateCatalogReturnsOnlyKnownTemplates(t *testing.T) {
	list := ListTemplates()
	if len(list) != 3 {
		t.Fatalf("ListTemplates() returned %d templates, want 3", len(list))
	}
	for _, template := range list {
		if template.Code == "" || template.ImageReference == "" {
			t.Errorf("template has empty code or image reference: %+v", template)
		}
		if template.CPUQuotaMilli <= 0 || template.MemoryLimitMB <= 0 || template.PIDsLimit <= 0 || template.MaxRuntimeSeconds <= 0 {
			t.Errorf("template has invalid resource limits: %+v", template)
		}
		if len(template.ImageReference) < 7 || template.ImageReference[:7] != "fake://" {
			t.Errorf("template image reference %q must remain inert fake:// metadata", template.ImageReference)
		}
	}
	if _, err := GetTemplate("user-supplied-image"); !errors.Is(err, ErrTemplateNotFound) {
		t.Fatalf("GetTemplate() error = %v, want ErrTemplateNotFound", err)
	}
}

func TestTemplateCatalogReturnsCopy(t *testing.T) {
	list := ListTemplates()
	list[0].Name = "changed by caller"

	again, err := GetTemplate("python-basic")
	if err != nil {
		t.Fatal(err)
	}
	if again.Name == "changed by caller" {
		t.Fatal("caller modified the server-side template catalog")
	}
}

func TestFakeRuntimeLifecycle(t *testing.T) {
	ctx := context.Background()
	runtime := NewFakeRuntime()
	id, err := runtime.Create(ctx, "python-basic", "create-1")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if id == "" || len(id) != len("fake-container-")+16 {
		t.Fatalf("runtime ID = %q, want deterministic fake ID", id)
	}
	if state, ok := runtime.State(id); !ok || state != "stopped" {
		t.Fatalf("initial state = %q, exists=%v; want stopped", state, ok)
	}
	if err := runtime.Start(ctx, id); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if state, _ := runtime.State(id); state != "running" {
		t.Fatalf("state after Start() = %q, want running", state)
	}
	if err := runtime.Stop(ctx, id); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if err := runtime.Remove(ctx, id); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if _, ok := runtime.State(id); ok {
		t.Fatal("container still exists after Remove()")
	}
}

func TestFakeRuntimeRejectsInvalidTransitions(t *testing.T) {
	ctx := context.Background()
	runtime := NewFakeRuntime()
	id, err := runtime.Create(ctx, "node-basic", "create-2")
	if err != nil {
		t.Fatal(err)
	}

	if err := runtime.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Start(ctx, id); err != nil {
		t.Fatalf("repeated Start() should be idempotent: %v", err)
	}
	if err := runtime.Remove(ctx, id); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("Remove() while running error = %v, want ErrInvalidState", err)
	}
	if err := runtime.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Stop(ctx, id); err != nil {
		t.Fatalf("repeated Stop() should be idempotent: %v", err)
	}
}

func TestFakeRuntimeInjectedFailuresDoNotChangeState(t *testing.T) {
	ctx := context.Background()
	runtime := NewFakeRuntime()
	injected := errors.New("test failure")
	runtime.FailNext(OperationCreate, injected)
	if _, err := runtime.Create(ctx, "go-basic", "create-3"); !errors.Is(err, injected) {
		t.Fatalf("Create() error = %v, want injected error", err)
	}

	id, err := runtime.Create(ctx, "go-basic", "create-3")
	if err != nil {
		t.Fatal(err)
	}
	runtime.FailNext(OperationStart, injected)
	if err := runtime.Start(ctx, id); !errors.Is(err, injected) {
		t.Fatalf("Start() error = %v, want injected error", err)
	}
	if state, _ := runtime.State(id); state != "stopped" {
		t.Fatalf("state after failed Start() = %q, want stopped", state)
	}

	runtime.FailNext(OperationRemove, injected)
	if err := runtime.Remove(ctx, id); !errors.Is(err, injected) {
		t.Fatalf("Remove() error = %v, want injected error", err)
	}
	if state, ok := runtime.State(id); !ok || state != "stopped" {
		t.Fatalf("container after failed Remove() = %q, exists=%v; want stopped/existing", state, ok)
	}
}

func TestFakeRuntimeHonorsCanceledContext(t *testing.T) {
	runtime := NewFakeRuntime()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := runtime.Create(ctx, "python-basic", "create-1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Create() error = %v, want context.Canceled", err)
	}
}

func TestFakeRuntimeRejectsUnknownTemplateCode(t *testing.T) {
	runtime := NewFakeRuntime()
	if _, err := runtime.Create(context.Background(), "untrusted-image", "create-bad"); !errors.Is(err, ErrTemplateNotFound) {
		t.Fatalf("Create() error = %v, want ErrTemplateNotFound", err)
	}
}

func TestFakeRuntimeCreateIsIdempotent(t *testing.T) {
	runtime := NewFakeRuntime()
	ctx := context.Background()

	first, err := runtime.Create(ctx, "python-basic", "job-create-1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := runtime.Create(ctx, "python-basic", "job-create-1")
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("idempotent create IDs differ: %q != %q", first, second)
	}
	if err := runtime.Start(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Start(ctx, first); err != nil {
		t.Fatalf("repeated Start() should be idempotent: %v", err)
	}
	if err := runtime.Stop(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Stop(ctx, first); err != nil {
		t.Fatalf("repeated Stop() should be idempotent: %v", err)
	}
	if err := runtime.Remove(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Remove(ctx, first); err != nil {
		t.Fatalf("repeated Remove() should be idempotent: %v", err)
	}
}

func TestFakeRuntimeRejectsCreateKeyWithDifferentTemplate(t *testing.T) {
	runtime := NewFakeRuntime()
	ctx := context.Background()
	if _, err := runtime.Create(ctx, "python-basic", "same-key"); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.Create(ctx, "go-basic", "same-key"); !errors.Is(err, ErrCreateConflict) {
		t.Fatalf("Create() error = %v, want ErrCreateConflict", err)
	}
}

func TestFakeRuntimeIDIsStableAcrossRuntimeInstances(t *testing.T) {
	ctx := context.Background()
	first := NewFakeRuntime()
	second := NewFakeRuntime()

	id1, err := first.Create(ctx, "python-basic", "same-persisted-job-uuid")
	if err != nil {
		t.Fatal(err)
	}
	id2, err := second.Create(ctx, "python-basic", "same-persisted-job-uuid")
	if err != nil {
		t.Fatal(err)
	}
	if id1 != id2 {
		t.Fatalf("same durable job key produced different runtime IDs: %q != %q", id1, id2)
	}
}
