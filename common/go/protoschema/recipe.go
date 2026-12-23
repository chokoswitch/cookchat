// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package protoschema

import "slices"

var recipeFields = []string{"title", "description", "ingredients", "additionalIngredients", "steps", "servingSize"}

// AddRecipeRequest contains only the fields populated by GenerateRecipe.
var AddRecipeRequest = recipeSchema("frontendapi.AddRecipeRequest", recipeFields)

// RecipeContent is the text shared by translation and rewriting.
var RecipeContent = recipeContent(false)

// SourcedRecipeContent requires a source URL for every recipe in a chat plan.
var SourcedRecipeContent = recipeContent(true)

func recipeContent(sourced bool) map[string]any {
	fields := slices.Concat(recipeFields, []string{"notes"})
	schema := recipeSchema("frontendapi.Recipe", fields)
	schema["description"] = "The text content of a recipe."

	// The API exposes a source enum. The stored recipe text carries the URL instead.
	object(schema, "properties")["sourceUrl"] = map[string]any{
		"type":        "string",
		"description": "The source URL of the recipe if externally sourced.",
	}
	if sourced {
		schema["required"] = append(fields, "sourceUrl")
	}
	return schema
}

// Only request text, even if the API gains new metadata or image fields.
// ProtoJSON permits missing lists, but the model should explicitly return [].
func recipeSchema(name string, fields []string) map[string]any {
	schema := MustLoad(name)
	keep(schema, fields...)
	props := object(schema, "properties")
	keep(object(props, "steps", "items"), "description")
	keep(object(props, "additionalIngredients", "items"), "title", "ingredients")
	return schema
}

func keep(schema map[string]any, names ...string) {
	properties := object(schema, "properties")
	selected := make(map[string]any, len(names))
	for _, name := range names {
		selected[name] = object(properties, name)
	}
	schema["properties"] = selected
	schema["required"] = names
}

func object(schema map[string]any, path ...string) map[string]any {
	for _, name := range path {
		child, ok := schema[name].(map[string]any)
		if !ok {
			panic("protoschema: missing object " + name)
		}
		schema = child
	}
	return schema
}
