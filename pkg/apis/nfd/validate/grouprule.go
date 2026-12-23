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
	"sort"

	"k8s.io/apimachinery/pkg/util/validation/field"

	nfdv1alpha1 "sigs.k8s.io/node-feature-discovery/api/nfd/v1alpha1"
)

// GroupRule validates a GroupRule and returns a list of field errors.
func GroupRule(rule *nfdv1alpha1.GroupRule, fldPath *field.Path) (allErrs field.ErrorList) {
	if rule == nil {
		return append(allErrs, field.Required(fldPath, "rule must not be nil"))
	}

	if rule.Name == "" {
		allErrs = append(allErrs, field.Required(fldPath.Child("name"), "name cannot be empty"))
	}

	for _, err := range Template(rule.VarsTemplate) {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("varsTemplate"), rule.VarsTemplate, err.Error()))
	}

	allErrs = append(allErrs, validateFeatureMatcher(rule.MatchFeatures, fldPath.Child("matchFeatures"))...)
	for i := range rule.MatchAny {
		matchAnyPath := fldPath.Child("matchAny").Index(i)
		allErrs = append(allErrs, validateFeatureMatcher(rule.MatchAny[i].MatchFeatures, matchAnyPath.Child("matchFeatures"))...)
	}

	return allErrs
}

// MatchExpression validates a MatchExpression and returns a list of field errors.
func MatchExpression(expression *nfdv1alpha1.MatchExpression, fldPath *field.Path) (allErrs field.ErrorList) {
	if expression == nil {
		return append(allErrs, field.Required(fldPath, "expression must not be nil"))
	}

	var detail string
	switch expression.Op {
	case nfdv1alpha1.MatchAny, nfdv1alpha1.MatchExists, nfdv1alpha1.MatchDoesNotExist,
		nfdv1alpha1.MatchIsTrue, nfdv1alpha1.MatchIsFalse:
		if len(expression.Value) != 0 {
			detail = fmt.Sprintf("must be empty for operator %q", expression.Op)
		}
	case nfdv1alpha1.MatchIn, nfdv1alpha1.MatchNotIn, nfdv1alpha1.MatchInRegexp:
		if len(expression.Value) < 1 {
			detail = fmt.Sprintf("must contain at least one element for operator %q", expression.Op)
		}
	case nfdv1alpha1.MatchGt, nfdv1alpha1.MatchGe, nfdv1alpha1.MatchLt, nfdv1alpha1.MatchLe:
		if len(expression.Value) != 1 {
			detail = fmt.Sprintf("must contain exactly one element for operator %q", expression.Op)
		}
	case nfdv1alpha1.MatchGtLt, nfdv1alpha1.MatchGeLe:
		if len(expression.Value) != 2 {
			detail = fmt.Sprintf("must contain exactly two elements for operator %q", expression.Op)
		}
	default:
		validOps := []nfdv1alpha1.MatchOp{
			nfdv1alpha1.MatchAny,
			nfdv1alpha1.MatchIn,
			nfdv1alpha1.MatchNotIn,
			nfdv1alpha1.MatchInRegexp,
			nfdv1alpha1.MatchExists,
			nfdv1alpha1.MatchDoesNotExist,
			nfdv1alpha1.MatchGt,
			nfdv1alpha1.MatchGe,
			nfdv1alpha1.MatchLt,
			nfdv1alpha1.MatchLe,
			nfdv1alpha1.MatchGtLt,
			nfdv1alpha1.MatchGeLe,
			nfdv1alpha1.MatchIsTrue,
			nfdv1alpha1.MatchIsFalse,
		}
		return append(allErrs, field.NotSupported(fldPath.Child("op"), expression.Op, validOps))
	}

	if detail != "" {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("value"), expression.Value, detail))
	}
	return allErrs
}

func validateFeatureMatcher(matcher nfdv1alpha1.FeatureMatcher, fldPath *field.Path) (allErrs field.ErrorList) {
	for i, term := range matcher {
		termPath := fldPath.Index(i)
		for _, err := range MatchFeatures(nfdv1alpha1.FeatureMatcher{term}) {
			allErrs = append(allErrs, field.Invalid(termPath.Child("feature"), term.Feature, err.Error()))
		}

		if term.MatchName != nil {
			allErrs = append(allErrs, MatchExpression(term.MatchName, termPath.Child("matchName"))...)
		}

		if term.MatchExpressions != nil {
			expressionsPath := termPath.Child("matchExpressions")
			keys := make([]string, 0, len(*term.MatchExpressions))
			for key := range *term.MatchExpressions {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				expression := (*term.MatchExpressions)[key]
				allErrs = append(allErrs, MatchExpression(expression, expressionsPath.Key(key))...)
			}
		}
	}
	return allErrs
}
