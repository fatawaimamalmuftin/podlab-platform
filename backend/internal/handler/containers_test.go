package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestDecodeStrictJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type request struct {
		TemplateCode string `json:"template_code"`
	}
	tests := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{name: "valid", body: `{"template_code":"python-basic"}`},
		{name: "reject image override", body: `{"template_code":"python-basic","image":"evil/image"}`, wantErr: true},
		{name: "reject command", body: `{"template_code":"python-basic","command":"sh"}`, wantErr: true},
		{name: "reject multiple JSON values", body: `{"template_code":"python-basic"} {}`, wantErr: true},
		{name: "reject oversized request", body: `{"template_code":"` + strings.Repeat("a", maxAPIRequestBytes) + `"}`, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(tc.body))
			var got request
			err := decodeStrictJSON(c, &got)
			if (err != nil) != tc.wantErr {
				t.Fatalf("decodeStrictJSON() error = %v, wantErr=%v", err, tc.wantErr)
			}
			if err == nil && got.TemplateCode != "python-basic" {
				t.Fatalf("template_code = %q", got.TemplateCode)
			}
		})
	}
}
