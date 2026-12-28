package model_test

import (
	"testing"

	"github.com/exiguus/fedimatch/internal/model"
)

func TestComponentContribution(t *testing.T) {
	t.Parallel()
	// Dyadic fractions keep the float comparisons exact.
	const (
		cosineHalf          = 0.5
		cosineThreeQuarters = 0.75
		weightHalf          = 0.5
		wantQuarter         = 0.25
		wantThreeEighths    = 0.375
	)
	tests := []struct {
		name      string
		component model.Component
		want      float64
	}{
		{
			name: "zero cosine",
			component: model.Component{
				Category: model.CategoryWords,
				Section:  model.SectionProfile,
				Cosine:   0,
				Weight:   weightHalf,
			},
			want: 0,
		},
		{
			name: "zero weight",
			component: model.Component{
				Category: model.CategoryHashtags,
				Section:  model.SectionContent,
				Cosine:   cosineHalf,
				Weight:   0,
			},
			want: 0,
		},
		{
			name: "half cosine times half weight",
			component: model.Component{
				Category: model.CategoryWords,
				Section:  model.SectionProfile,
				Cosine:   cosineHalf,
				Weight:   weightHalf,
			},
			want: wantQuarter,
		},
		{
			name: "full cosine times full weight",
			component: model.Component{
				Category: model.CategoryWords,
				Section:  model.SectionContent,
				Cosine:   1,
				Weight:   1,
			},
			want: 1,
		},
		{
			name: "three quarter cosine times half weight",
			component: model.Component{
				Category: model.CategoryHashtags,
				Section:  model.SectionProfile,
				Cosine:   cosineThreeQuarters,
				Weight:   weightHalf,
			},
			want: wantThreeEighths,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := test.component.Contribution(); got != test.want {
				t.Errorf("Contribution() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestBreakdownCategorySubtotal(t *testing.T) {
	t.Parallel()
	// Dyadic fractions keep the float comparisons exact.
	const (
		cosineHalf       = 0.5
		cosineQuarter    = 0.25
		weightHalf       = 0.5
		weightQuarter    = 0.25
		wordsSubtotal    = 0.5
		hashtagsSubtotal = 0.75
		similarityTotal  = 1.25
	)
	breakdown := model.Breakdown{
		Components: []model.Component{
			{
				Category: model.CategoryWords,
				Section:  model.SectionProfile,
				Cosine:   cosineHalf,
				Weight:   weightHalf,
			},
			{
				Category: model.CategoryWords,
				Section:  model.SectionContent,
				Cosine:   cosineQuarter,
				Weight:   1,
			},
			{
				Category: model.CategoryHashtags,
				Section:  model.SectionProfile,
				Cosine:   cosineHalf,
				Weight:   1,
			},
			{
				Category: model.CategoryHashtags,
				Section:  model.SectionContent,
				Cosine:   1,
				Weight:   weightQuarter,
			},
		},
		Similarity: similarityTotal,
	}
	emptyBreakdown := model.Breakdown{Components: nil, Similarity: 0}
	tests := []struct {
		name      string
		breakdown model.Breakdown
		category  string
		want      float64
	}{
		{
			name:      "words subtotal sums both sections",
			breakdown: breakdown,
			category:  model.CategoryWords,
			want:      wordsSubtotal,
		},
		{
			name:      "hashtags subtotal sums both sections",
			breakdown: breakdown,
			category:  model.CategoryHashtags,
			want:      hashtagsSubtotal,
		},
		{
			name:      "unknown category sums to zero",
			breakdown: breakdown,
			category:  "unknown",
			want:      0,
		},
		{
			name:      "empty breakdown sums to zero",
			breakdown: emptyBreakdown,
			category:  model.CategoryWords,
			want:      0,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := test.breakdown.CategorySubtotal(test.category); got != test.want {
				t.Errorf("CategorySubtotal(%q) = %v, want %v", test.category, got, test.want)
			}
		})
	}
}
