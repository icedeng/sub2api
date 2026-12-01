package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestQualityQuestionCreateAcceptsExistingFormPayload(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/questions", strings.NewReader(`{
		"id": 0, "version": 0, "updated_at": "",
		"name": "Base64 question", "kind": "math", "prompt": "V2hhdCBpcyAyICsgMj8=",
		"method": "text", "expected": "The answer is four.", "enabled": true
	}`))
	c.Request.Header.Set("Content-Type", "application/json")

	var input qualityQuestionInput
	require.True(t, bindQuality(c, &input))
	require.Equal(t, "V2hhdCBpcyAyICsgMj8=", input.Prompt)
	require.Equal(t, "The answer is four.", input.Expected)
	require.True(t, input.Enabled)
}
