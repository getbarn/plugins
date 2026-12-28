package sdk_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/getbarn/plugins/sdk"
)

func TestServeAcceptsAPI1And2AndRejectsAPI3(t *testing.T) {
	p := sdk.Plugin{
		Recipes: map[string]sdk.Recipe{
			"demo": func(sdk.Project) (sdk.RecipeResult, error) {
				return sdk.RecipeResult{Layer: sdk.Layer{Env: map[string]string{"OK": "1"}}}, nil
			},
		},
	}
	for _, ver := range []int{1, 2} {
		in, _ := json.Marshal(sdk.Request{APIVersion: ver, Call: sdk.CallRecipe, Name: "demo", Dir: t.TempDir()})
		var out bytes.Buffer
		if err := sdk.Serve(p, bytes.NewReader(in), &out); err != nil {
			t.Fatalf("api %d Serve error: %v", ver, err)
		}
		var res struct {
			Error string    `json:"error"`
			Layer sdk.Layer `json:"layer"`
		}
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("api %d unmarshal: %v", ver, err)
		}
		if res.Error != "" || res.Layer.Env["OK"] != "1" {
			t.Fatalf("api %d response = %+v", ver, res)
		}
	}

	in, _ := json.Marshal(sdk.Request{APIVersion: 3, Call: sdk.CallRecipe, Name: "demo", Dir: t.TempDir()})
	var out bytes.Buffer
	if err := sdk.Serve(p, bytes.NewReader(in), &out); err != nil {
		t.Fatalf("api 3 Serve error: %v", err)
	}
	if !strings.Contains(out.String(), "Plugin API versions 1–2") {
		t.Fatalf("api 3 output = %q, want version range error", out.String())
	}
}
