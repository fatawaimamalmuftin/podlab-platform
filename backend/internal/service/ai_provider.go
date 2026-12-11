package service

import (
	"context"
	"errors"
	"strings"
)

const AIProviderMock = "mock"
const AIModelPodLabTextBasic = "podlab-text-basic"

type AIModelDTO struct {
	Code                     string `json:"code"`
	Name                     string `json:"name"`
	Provider                 string `json:"provider"`
	Description              string `json:"description"`
	InputPricePerTokenMinor  int64  `json:"input_price_per_token_minor"`
	OutputPricePerTokenMinor int64  `json:"output_price_per_token_minor"`
	MaxInputCharacters       int    `json:"max_input_characters"`
	MaxOutputTokens          int    `json:"max_output_tokens"`
	Currency                 string `json:"currency"`
}

type AIProviderInput struct {
	ModelCode string
	Prompt    string
	MaxTokens int
}

type AIProviderOutput struct {
	Text         string
	OutputTokens int
}

type AIProvider interface {
	Generate(ctx context.Context, in AIProviderInput) (*AIProviderOutput, error)
}

type MockAIProvider struct{}

func NewMockAIProvider() AIProvider { return &MockAIProvider{} }

func (p *MockAIProvider) Generate(ctx context.Context, in AIProviderInput) (*AIProviderOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if in.ModelCode != AIModelPodLabTextBasic {
		return nil, ErrAIModelNotFound
	}
	words := strings.Fields("This is a deterministic mock response from PodLab.")
	if in.MaxTokens < 1 {
		return nil, ErrAIInvalidInput
	}
	if in.MaxTokens < len(words) {
		words = words[:in.MaxTokens]
	}
	return &AIProviderOutput{Text: strings.Join(words, " "), OutputTokens: len(words)}, nil
}

var ErrAIProviderFailed = errors.New("AI provider failed")
