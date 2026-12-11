package service

import (
	"context"
	"errors"
	"testing"
)

func TestEstimateAITokensUsesWhitespaceSeparatedWords(t *testing.T) {
	if got := estimateAITokens("  Hello   PodLab\nAI "); got != 3 {
		t.Fatalf("estimateAITokens()=%d, want 3", got)
	}
	if got := estimateAITokens(" "); got != 0 {
		t.Fatalf("estimateAITokens(blank)=%d, want 0", got)
	}
}

func TestAIRequestHashStableAndSensitive(t *testing.T) {
	baseInput := AICompletionInput{UserID: "user-1", ModelCode: AIModelPodLabTextBasic, Prompt: "hello", MaxTokens: 16}
	base := aiRequestHash(baseInput)
	if aiRequestHash(baseInput) != base {
		t.Fatal("same request produced a different hash")
	}
	changed := []AICompletionInput{
		{UserID: "user-2", ModelCode: baseInput.ModelCode, Prompt: baseInput.Prompt, MaxTokens: 16},
		{UserID: baseInput.UserID, ModelCode: baseInput.ModelCode, Prompt: "changed", MaxTokens: 16},
		{UserID: baseInput.UserID, ModelCode: baseInput.ModelCode, Prompt: baseInput.Prompt, MaxTokens: 17},
	}
	for _, input := range changed {
		if aiRequestHash(input) == base {
			t.Fatal("changed request produced the same hash")
		}
	}
}

func TestValidateAIIdempotencyKey(t *testing.T) {
	if err := validateAIIdempotencyKey("ai-request-1"); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	for _, key := range []string{"", " ", string(make([]byte, 129))} {
		if !errors.Is(validateAIIdempotencyKey(key), ErrAIInvalidIdempotencyKey) {
			t.Errorf("key length %d was not rejected", len(key))
		}
	}
}

func TestMockAIProviderIsDeterministicAndHonorsMaxTokens(t *testing.T) {
	provider := NewMockAIProvider()
	first, err := provider.Generate(context.Background(), AIProviderInput{ModelCode: AIModelPodLabTextBasic, Prompt: "hello", MaxTokens: 3})
	if err != nil {
		t.Fatal(err)
	}
	second, err := provider.Generate(context.Background(), AIProviderInput{ModelCode: AIModelPodLabTextBasic, Prompt: "different prompt", MaxTokens: 3})
	if err != nil {
		t.Fatal(err)
	}
	if first.Text != second.Text || first.OutputTokens != 3 || estimateAITokens(first.Text) != 3 {
		t.Fatalf("mock output not deterministic or bounded: first=%+v second=%+v", first, second)
	}
}

func TestMockAIProviderRejectsUnknownModelAndCanceledContext(t *testing.T) {
	provider := NewMockAIProvider()
	if _, err := provider.Generate(context.Background(), AIProviderInput{ModelCode: "other", MaxTokens: 3}); !errors.Is(err, ErrAIModelNotFound) {
		t.Fatalf("unknown model error=%v, want ErrAIModelNotFound", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := provider.Generate(ctx, AIProviderInput{ModelCode: AIModelPodLabTextBasic, MaxTokens: 3}); err == nil {
		t.Fatal("expected canceled context to fail")
	}
}

func TestAIWalletReferenceIDIsScopedToUserAndIdempotencyKey(t *testing.T) {
	base := aiWalletReferenceID("user-1", "request-1")
	if again := aiWalletReferenceID("user-1", "request-1"); again != base {
		t.Fatal("same user and idempotency key produced a different reference ID")
	}
	if aiWalletReferenceID("user-2", "request-1") == base {
		t.Fatal("reference ID was not scoped to the user")
	}
	if aiWalletReferenceID("user-1", "request-2") == base {
		t.Fatal("reference ID was not scoped to the idempotency key")
	}
}
