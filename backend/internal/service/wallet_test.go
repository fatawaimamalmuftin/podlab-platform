package service

import (
	"errors"
	"math"
	"testing"
)

func TestValidateAmount(t *testing.T) {
	for _, amount := range []int64{0, -1, -1000, math.MinInt64} {
		if err := validateAmount(amount); !errors.Is(err, ErrInvalidAmount) {
			t.Errorf("validateAmount(%d) error = %v, want ErrInvalidAmount", amount, err)
		}
	}
	for _, amount := range []int64{1, 1000, math.MaxInt64} {
		if err := validateAmount(amount); err != nil {
			t.Errorf("validateAmount(%d) error = %v, want nil", amount, err)
		}
	}
}

func TestNormalizeCurrency(t *testing.T) {
	valid := map[string]string{
		"":      DefaultCurrency,
		"IDR":   DefaultCurrency,
		"idr":   DefaultCurrency,
		" idr ": DefaultCurrency,
	}
	for in, want := range valid {
		got, err := normalizeCurrency(in)
		if err != nil || got != want {
			t.Errorf("normalizeCurrency(%q) = %q, %v; want %q, nil", in, got, err, want)
		}
	}
	for _, in := range []string{"USD", "EUR", "ID", "IDR1", "US D"} {
		if _, err := normalizeCurrency(in); !errors.Is(err, ErrInvalidCurrency) {
			t.Errorf("normalizeCurrency(%q) error = %v, want ErrInvalidCurrency", in, err)
		}
	}
}

func TestCheckedAddOverflow(t *testing.T) {
	cases := []struct {
		a, b    int64
		want    int64
		wantErr bool
	}{
		{0, 0, 0, false},
		{1000, 500, 1500, false},
		{math.MaxInt64, 0, math.MaxInt64, false},
		{math.MaxInt64, 1, 0, true},
		{math.MaxInt64, math.MaxInt64, 0, true},
		{math.MinInt64, -1, 0, true},
		{math.MinInt64, 0, math.MinInt64, false},
		{-500, -500, -1000, false},
	}
	for _, tc := range cases {
		got, err := checkedAdd(tc.a, tc.b)
		if tc.wantErr {
			if !errors.Is(err, ErrAmountOverflow) {
				t.Errorf("checkedAdd(%d, %d) error = %v, want ErrAmountOverflow", tc.a, tc.b, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("checkedAdd(%d, %d) = %d, %v; want %d, nil", tc.a, tc.b, got, err, tc.want)
		}
	}
}

func TestCheckedSubOverflow(t *testing.T) {
	cases := []struct {
		a, b    int64
		want    int64
		wantErr bool
	}{
		{1000, 1, 999, false},
		{math.MinInt64, 1, 0, true},
		{math.MaxInt64, -1, 0, true},
		{math.MaxInt64, 0, math.MaxInt64, false},
		{0, math.MinInt64, 0, true},
	}
	for _, tc := range cases {
		got, err := checkedSub(tc.a, tc.b)
		if tc.wantErr {
			if !errors.Is(err, ErrAmountOverflow) {
				t.Errorf("checkedSub(%d, %d) error = %v, want ErrAmountOverflow", tc.a, tc.b, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("checkedSub(%d, %d) = %d, %v; want %d, nil", tc.a, tc.b, got, err, tc.want)
		}
	}
}

func TestCanonicalRequestHashStableAndSensitive(t *testing.T) {
	base := canonicalRequestHash(OperationDebit, "wallet-1", "IDR", 100, "", "order", "o-1")
	again := canonicalRequestHash(OperationDebit, "wallet-1", "IDR", 100, "", "order", "o-1")
	if base != again {
		t.Fatalf("hash not stable: %q != %q", base, again)
	}
	if len(base) != 64 {
		t.Fatalf("hash length = %d, want 64 hex chars", len(base))
	}

	different := []string{
		canonicalRequestHash(OperationCredit, "wallet-1", "IDR", 100, "", "order", "o-1"),
		canonicalRequestHash(OperationDebit, "wallet-2", "IDR", 100, "", "order", "o-1"),
		canonicalRequestHash(OperationDebit, "wallet-1", "IDR", 101, "", "order", "o-1"),
		canonicalRequestHash(OperationDebit, "wallet-1", "IDR", 100, "res-1", "order", "o-1"),
		canonicalRequestHash(OperationDebit, "wallet-1", "IDR", 100, "", "order", "o-2"),
		canonicalRequestHash(OperationCapture, "wallet-1", "IDR", 100, "", "order", "o-1"),
	}
	for i, h := range different {
		if h == base {
			t.Errorf("different[%d] hash unexpectedly equals base hash", i)
		}
	}
}

func TestComputeBalances(t *testing.T) {
	cases := []struct {
		name                         string
		operation                    string
		available, reserved, amount  int64
		wantAvailable, wantReserved  int64
		wantAvailDelta, wantResDelta int64
		wantErr                      error
	}{
		{"credit", OperationCredit, 1000, 0, 500, 1500, 0, 500, 0, nil},
		{"debit", OperationDebit, 1000, 0, 100, 900, 0, -100, 0, nil},
		{"debit insufficient", OperationDebit, 50, 0, 100, 0, 0, 0, 0, ErrInsufficientFunds},
		{"reserve", OperationReserve, 1000, 0, 300, 700, 300, -300, 300, nil},
		{"reserve insufficient", OperationReserve, 100, 0, 300, 0, 0, 0, 0, ErrInsufficientFunds},
		{"capture", OperationCapture, 700, 300, 200, 700, 100, 0, -200, nil},
		{"capture exceeds reserved", OperationCapture, 700, 100, 200, 0, 0, 0, 0, ErrInsufficientFunds},
		{"release", OperationRelease, 700, 300, 100, 800, 200, 100, -100, nil},
		{"release exceeds reserved", OperationRelease, 700, 50, 100, 0, 0, 0, 0, ErrInsufficientFunds},
		{"credit overflow", OperationCredit, math.MaxInt64, 0, 1, 0, 0, 0, 0, ErrAmountOverflow},
		{"reserve overflow", OperationReserve, 1000, math.MaxInt64, 1, 0, 0, 0, 0, ErrAmountOverflow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			avail, res, availDelta, resDelta, err := computeBalances(tc.operation, tc.available, tc.reserved, tc.amount)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if avail != tc.wantAvailable || res != tc.wantReserved || availDelta != tc.wantAvailDelta || resDelta != tc.wantResDelta {
				t.Fatalf("got avail=%d res=%d availDelta=%d resDelta=%d; want %d/%d %d/%d",
					avail, res, availDelta, resDelta, tc.wantAvailable, tc.wantReserved, tc.wantAvailDelta, tc.wantResDelta)
			}
		})
	}
}

func TestValidateIdempotencyKey(t *testing.T) {
	if err := validateIdempotencyKey("key-1"); err != nil {
		t.Errorf("valid key rejected: %v", err)
	}
	for _, key := range []string{"", string(make([]byte, 129))} {
		if err := validateIdempotencyKey(key); !errors.Is(err, ErrInvalidIdempotencyKey) {
			t.Errorf("validateIdempotencyKey(%q) error = %v, want ErrInvalidIdempotencyKey", key, err)
		}
	}
}
