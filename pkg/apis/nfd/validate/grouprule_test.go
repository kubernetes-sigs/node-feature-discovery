/*
Copyright 2026 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package validate

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/util/validation/field"

	nfdv1alpha1 "sigs.k8s.io/node-feature-discovery/api/nfd/v1alpha1"
)

func TestMatchExpression(t *testing.T) {
	tests := []struct {
		name    string
		op      nfdv1alpha1.MatchOp
		valid   [][]string
		invalid []struct {
			name   string
			values []string
		}
	}{
		{
			name:  "MatchAny",
			op:    nfdv1alpha1.MatchAny,
			valid: [][]string{nil},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "one value", values: []string{"value"}},
			},
		},
		{
			name:  "Exists",
			op:    nfdv1alpha1.MatchExists,
			valid: [][]string{nil},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "one value", values: []string{"value"}},
			},
		},
		{
			name:  "DoesNotExist",
			op:    nfdv1alpha1.MatchDoesNotExist,
			valid: [][]string{nil},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "one value", values: []string{"value"}},
			},
		},
		{
			name:  "IsTrue",
			op:    nfdv1alpha1.MatchIsTrue,
			valid: [][]string{nil},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "one value", values: []string{"value"}},
			},
		},
		{
			name:  "IsFalse",
			op:    nfdv1alpha1.MatchIsFalse,
			valid: [][]string{nil},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "one value", values: []string{"value"}},
			},
		},
		{
			name:  "In",
			op:    nfdv1alpha1.MatchIn,
			valid: [][]string{{"value"}, {"value", "other"}},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "no values"},
			},
		},
		{
			name:  "NotIn",
			op:    nfdv1alpha1.MatchNotIn,
			valid: [][]string{{"value"}, {"value", "other"}},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "no values"},
			},
		},
		{
			name:  "InRegexp",
			op:    nfdv1alpha1.MatchInRegexp,
			valid: [][]string{{"("}, {"value", "other"}},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "no values"},
			},
		},
		{
			name:  "Gt",
			op:    nfdv1alpha1.MatchGt,
			valid: [][]string{{"not-a-number"}},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "no values"},
				{name: "two values", values: []string{"1", "2"}},
			},
		},
		{
			name:  "Ge",
			op:    nfdv1alpha1.MatchGe,
			valid: [][]string{{"1"}},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "no values"},
				{name: "two values", values: []string{"1", "2"}},
			},
		},
		{
			name:  "Lt",
			op:    nfdv1alpha1.MatchLt,
			valid: [][]string{{"1"}},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "no values"},
				{name: "two values", values: []string{"1", "2"}},
			},
		},
		{
			name:  "Le",
			op:    nfdv1alpha1.MatchLe,
			valid: [][]string{{"1"}},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "no values"},
				{name: "two values", values: []string{"1", "2"}},
			},
		},
		{
			name:  "GtLt",
			op:    nfdv1alpha1.MatchGtLt,
			valid: [][]string{{"2", "1"}},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "no values"},
				{name: "one value", values: []string{"1"}},
				{name: "three values", values: []string{"1", "2", "3"}},
			},
		},
		{
			name:  "GeLe",
			op:    nfdv1alpha1.MatchGeLe,
			valid: [][]string{{"2", "1"}},
			invalid: []struct {
				name   string
				values []string
			}{
				{name: "no values"},
				{name: "one value", values: []string{"1"}},
				{name: "three values", values: []string{"1", "2", "3"}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i, values := range tt.valid {
				t.Run(fmt.Sprintf("valid_%d", i), func(t *testing.T) {
					expression := &nfdv1alpha1.MatchExpression{
						Op:    tt.op,
						Value: nfdv1alpha1.MatchValue(values),
					}
					assert.Empty(t, MatchExpression(expression, field.NewPath("expression")))
				})
			}
			for _, invalid := range tt.invalid {
				t.Run("invalid_"+invalid.name, func(t *testing.T) {
					expression := &nfdv1alpha1.MatchExpression{
						Op:    tt.op,
						Value: nfdv1alpha1.MatchValue(invalid.values),
					}
					errs := MatchExpression(expression, field.NewPath("expression"))
					assertSingleFieldError(t, errs, field.ErrorTypeInvalid, "expression.value")
				})
			}
		})
	}

	t.Run("unknown operator with a value", func(t *testing.T) {
		expression := &nfdv1alpha1.MatchExpression{
			Op:    nfdv1alpha1.MatchOp("Unknown"),
			Value: nfdv1alpha1.MatchValue{"value"},
		}
		errs := MatchExpression(expression, field.NewPath("expression"))
		assertSingleFieldError(t, errs, field.ErrorTypeNotSupported, "expression.op")
	})

	t.Run("nil expression", func(t *testing.T) {
		errs := MatchExpression(nil, field.NewPath("expression"))
		assertSingleFieldError(t, errs, field.ErrorTypeRequired, "expression")
	})
}

func TestGroupRule(t *testing.T) {
	root := field.NewPath("spec", "rules").Index(0)

	t.Run("nil rule", func(t *testing.T) {
		errs := GroupRule(nil, root)
		assertSingleFieldError(t, errs, field.ErrorTypeRequired, "spec.rules[0]")
	})

	t.Run("valid rule", func(t *testing.T) {
		expressions := nfdv1alpha1.MatchExpressionSet{
			"key": &nfdv1alpha1.MatchExpression{Op: nfdv1alpha1.MatchExists},
		}
		rule := &nfdv1alpha1.GroupRule{
			Name:         "rule",
			VarsTemplate: "key=value",
			MatchFeatures: nfdv1alpha1.FeatureMatcher{
				{
					Feature:          "domain.feature",
					MatchExpressions: &expressions,
					MatchName: &nfdv1alpha1.MatchExpression{
						Op:    nfdv1alpha1.MatchInRegexp,
						Value: nfdv1alpha1.MatchValue{"^element$"},
					},
				},
			},
			MatchAny: []nfdv1alpha1.MatchAnyElem{
				{MatchFeatures: nfdv1alpha1.FeatureMatcher{{Feature: "domain.other"}}},
			},
		}
		assert.Empty(t, GroupRule(rule, root))
	})

	t.Run("empty name", func(t *testing.T) {
		errs := GroupRule(&nfdv1alpha1.GroupRule{}, root)
		assertSingleFieldError(t, errs, field.ErrorTypeRequired, "spec.rules[0].name")
	})

	t.Run("invalid varsTemplate", func(t *testing.T) {
		rule := &nfdv1alpha1.GroupRule{
			Name:         "rule",
			VarsTemplate: "{{.key1=value1,key2=value2}}",
		}
		errs := GroupRule(rule, root)
		assertSingleFieldError(t, errs, field.ErrorTypeInvalid, "spec.rules[0].varsTemplate")
	})

	t.Run("top-level feature name", func(t *testing.T) {
		rule := &nfdv1alpha1.GroupRule{
			Name: "rule",
			MatchFeatures: nfdv1alpha1.FeatureMatcher{
				{Feature: "domain.valid"},
				{Feature: "invalid-feature"},
			},
		}
		errs := GroupRule(rule, root)
		assertSingleFieldError(t, errs, field.ErrorTypeInvalid, "spec.rules[0].matchFeatures[1].feature")
	})

	t.Run("nested MatchAny paths", func(t *testing.T) {
		expressions := nfdv1alpha1.MatchExpressionSet{
			"key": &nfdv1alpha1.MatchExpression{
				Op:    nfdv1alpha1.MatchExists,
				Value: nfdv1alpha1.MatchValue{"value"},
			},
		}
		rule := &nfdv1alpha1.GroupRule{
			Name: "rule",
			MatchAny: []nfdv1alpha1.MatchAnyElem{
				{MatchFeatures: nfdv1alpha1.FeatureMatcher{{Feature: "domain.valid"}}},
				{MatchFeatures: nfdv1alpha1.FeatureMatcher{
					{Feature: "domain.valid"},
					{
						Feature:          "invalid-feature",
						MatchExpressions: &expressions,
						MatchName:        &nfdv1alpha1.MatchExpression{Op: nfdv1alpha1.MatchGt},
					},
				}},
			},
		}
		errs := GroupRule(rule, root)
		require.Len(t, errs, 3)
		fields := make([]string, 0, len(errs))
		for _, err := range errs {
			fields = append(fields, err.Field)
		}
		assert.Equal(t, []string{
			"spec.rules[0].matchAny[1].matchFeatures[1].feature",
			"spec.rules[0].matchAny[1].matchFeatures[1].matchName.value",
			"spec.rules[0].matchAny[1].matchFeatures[1].matchExpressions[key].value",
		}, fields)
	})

	t.Run("match expressions are sorted by key", func(t *testing.T) {
		first := nfdv1alpha1.MatchExpressionSet{
			"z-key": &nfdv1alpha1.MatchExpression{Op: nfdv1alpha1.MatchIn},
			"a-key": &nfdv1alpha1.MatchExpression{Op: nfdv1alpha1.MatchNotIn},
		}
		second := nfdv1alpha1.MatchExpressionSet{
			"a-key": &nfdv1alpha1.MatchExpression{Op: nfdv1alpha1.MatchNotIn},
			"z-key": &nfdv1alpha1.MatchExpression{Op: nfdv1alpha1.MatchIn},
		}
		firstRule := &nfdv1alpha1.GroupRule{
			Name: "rule",
			MatchFeatures: nfdv1alpha1.FeatureMatcher{
				{Feature: "domain.feature", MatchExpressions: &first},
			},
		}
		secondRule := &nfdv1alpha1.GroupRule{
			Name: "rule",
			MatchFeatures: nfdv1alpha1.FeatureMatcher{
				{Feature: "domain.feature", MatchExpressions: &second},
			},
		}

		for range 20 {
			firstErrs := GroupRule(firstRule, root)
			secondErrs := GroupRule(secondRule, root)
			require.Len(t, firstErrs, 2)
			require.Len(t, secondErrs, 2)
			assert.Equal(t, "spec.rules[0].matchFeatures[0].matchExpressions[a-key].value", firstErrs[0].Field)
			assert.Equal(t, firstErrs, secondErrs)
		}
	})
}

func assertSingleFieldError(t *testing.T, errs field.ErrorList, errorType field.ErrorType, fieldPath string) {
	t.Helper()
	require.Len(t, errs, 1)
	assert.Equal(t, errorType, errs[0].Type)
	assert.Equal(t, fieldPath, errs[0].Field)
}
