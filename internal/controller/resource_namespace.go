/*
Copyright Confidential Containers Contributors.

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

package controllers

import "fmt"

// validateResourceNamespace ensures resource lookups never cross namespaces.
// Reconcile rejects foreign KbsConfig objects up front; this helper protects
// lower-level helpers that are also callable directly.
func (r *KbsConfigReconciler) validateResourceNamespace() error {
	if r.kbsConfig == nil || r.kbsConfig.Namespace == "" || r.namespace == "" {
		return nil
	}
	if r.kbsConfig.Namespace != r.namespace {
		return fmt.Errorf("KbsConfig namespace %q does not match operator namespace %q",
			r.kbsConfig.Namespace, r.namespace)
	}
	return nil
}
