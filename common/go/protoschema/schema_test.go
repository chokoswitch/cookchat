// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package protoschema

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"
)

func TestMustLoad(t *testing.T) {
	t.Parallel()

	request := MustLoad("frontendapi.AddRecipeRequest")
	step := object(request, "properties", "steps", "items", "properties")
	if step["imageDataUrl"] == nil || step["image_data_url"] != nil {
		t.Fatalf("unexpected proto JSON field names: %v", step)
	}
	ingredient := object(request, "properties", "additionalIngredients", "items", "properties", "ingredients", "items")
	if !reflect.DeepEqual(ingredient, MustLoad("frontendapi.RecipeIngredient")) {
		t.Fatalf("nested ingredient does not match the standalone message: %v", ingredient)
	}
	if desc, _ := object(ingredient, "properties", "quantity")["description"].(string); desc == "" {
		t.Error("missing field comment")
	}
	if !reflect.DeepEqual(ingredient["required"], []any{"name", "quantity"}) {
		t.Errorf("unexpected ingredient requirements: %v", ingredient["required"])
	}

	delete(step, "description")
	again := MustLoad("frontendapi.AddRecipeRequest")
	if object(again, "properties", "steps", "items", "properties")["description"] == nil {
		t.Error("loading returned shared mutable schema data")
	}
}

func TestRecipeSchemas(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                         string
		schema                       map[string]any
		notes, source, requireSource bool
	}{
		{"add", AddRecipeRequest, false, false, false},
		{"content", RecipeContent, true, true, false},
		{"sourced", SourcedRecipeContent, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data, err := json.Marshal(tc.schema)
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"$ref", "$schema", "$id", "$defs"} {
				if bytes.Contains(data, []byte(`"`+key+`"`)) {
					t.Errorf("unexpected %s in %s", key, data)
				}
			}

			want := []string{"title", "description", "ingredients", "additionalIngredients", "steps", "servingSize"}
			if tc.notes {
				want = append(want, "notes")
			}
			if tc.source {
				want = append(want, "sourceUrl")
			}
			props := object(tc.schema, "properties")
			if got := slices.Sorted(maps.Keys(props)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
				t.Fatalf("fields = %v, want %v", got, want)
			}
			if tc.source && !tc.requireSource {
				want = want[:len(want)-1]
			}
			if !reflect.DeepEqual(tc.schema["required"], want) {
				t.Errorf("required = %v, want %v", tc.schema["required"], want)
			}

			step := object(props, "steps", "items")
			if len(object(step, "properties")) != 1 || !reflect.DeepEqual(step["required"], []string{"description"}) {
				t.Errorf("unexpected step fields: %v", step)
			}
			section := object(props, "additionalIngredients", "items")
			if !reflect.DeepEqual(section["required"], []string{"title", "ingredients"}) {
				t.Errorf("unexpected section requirements: %v", section)
			}
			if !reflect.DeepEqual(object(props, "ingredients", "items"), object(section, "properties", "ingredients", "items")) {
				t.Error("main and grouped ingredients differ")
			}
		})
	}
}
