// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package chatplan

import "testing"

func TestKyounoRyouriRecipeID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		url  string
		want string
	}{
		{url: "https://www.kyounoryouri.jp/recipe/21486_コクうま肉じゃが.html", want: "21486"},
		{url: "https://www.kyounoryouri.jp/recipe/602981_%E5%B0%8F%E6%9D%BE%E8%8F%9C.html", want: "602981"},
		{url: "https://www.kyounoryouri.jp/recipe/21486", want: "21486"},
		{url: "https://www.kyounoryouri.jp/recipe/", want: ""},
		{url: "https://www.kyounoryouri.jp/recipe/ranking", want: ""},
		{url: "https://www.kyounoryouri.jp/", want: ""},
		{url: "https://www.orangepage.net/news-daily/35901", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.url, func(t *testing.T) {
			t.Parallel()

			if got := kyounoRyouriRecipeID(tc.url); got != tc.want {
				t.Errorf("kyounoRyouriRecipeID(%q) = %q, want %q", tc.url, got, tc.want)
			}
		})
	}
}

func TestSirogohanRecipeID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		url  string
		want string
	}{
		{url: "https://www.sirogohan.com/recipe/butabaradaikon/", want: "butabaradaikon"},
		{url: "https://www.sirogohan.com/recipe/chickensaute", want: "chickensaute"},
		{url: "https://www.sirogohan.com/recipe/", want: ""},
		{url: "https://www.sirogohan.com/recipe/index/keyword:卵", want: ""},
		{url: "https://www.sirogohan.com/recipe/Bad Slug/", want: ""},
		{url: "https://www.sirogohan.com/", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.url, func(t *testing.T) {
			t.Parallel()

			if got := sirogohanRecipeID(tc.url); got != tc.want {
				t.Errorf("sirogohanRecipeID(%q) = %q, want %q", tc.url, got, tc.want)
			}
		})
	}
}
