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

import (
	"context"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	confidentialcontainersorgv1alpha1 "github.com/confidential-containers/trustee-operator/api/v1alpha1"
)

const (
	testOperatorNamespace = "trustee-operator-system"
	testTenantNamespace   = "tenant-a"
)

func newResourceAccessScheme(t *testing.T) *runtime.Scheme {
	t.Helper()

	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add corev1 to scheme: %v", err)
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add appsv1 to scheme: %v", err)
	}
	if err := confidentialcontainersorgv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add v1alpha1 to scheme: %v", err)
	}
	return scheme
}

// A tenant with edit/admin in its own namespace can create a KbsConfig there.
// The controller must ignore it instead of reading operator-namespace Secrets
// and running the ConfigMap migration against the operator namespace.
func TestReconcileRejectsKbsConfigOutsideOperatorNamespace(t *testing.T) {
	scheme := newResourceAccessScheme(t)

	operatorConfigMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "kbs-config",
			Namespace: testOperatorNamespace,
		},
		Data: map[string]string{"kbs-config.toml": "old-v1.1-format"},
	}
	operatorSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "kbs-auth-secret",
			Namespace: testOperatorNamespace,
		},
		Data: map[string][]byte{"key": []byte("secret-value")},
	}
	tenantKbsConfig := &confidentialcontainersorgv1alpha1.KbsConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "tenant-kbs-config",
			Namespace: testTenantNamespace,
		},
		Spec: confidentialcontainersorgv1alpha1.KbsConfigSpec{
			KbsConfigMapName:  "kbs-config",
			KbsAuthSecretName: "kbs-auth-secret",
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(operatorConfigMap, operatorSecret, tenantKbsConfig).
		Build()

	r := &KbsConfigReconciler{
		Client:    fakeClient,
		Scheme:    scheme,
		Recorder:  &events.FakeRecorder{},
		log:       logr.Discard(),
		namespace: testOperatorNamespace,
	}

	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      tenantKbsConfig.Name,
			Namespace: tenantKbsConfig.Namespace,
		},
	})
	if err != nil {
		t.Fatalf("Reconcile returned an error for a foreign KbsConfig: %v", err)
	}

	gotConfigMap := &corev1.ConfigMap{}
	if err := fakeClient.Get(context.Background(), client.ObjectKey{
		Name:      operatorConfigMap.Name,
		Namespace: operatorConfigMap.Namespace,
	}, gotConfigMap); err != nil {
		t.Fatalf("failed to get operator ConfigMap: %v", err)
	}
	if _, migrated := gotConfigMap.Annotations[MigrationAnnotation]; migrated {
		t.Fatalf("migration ran against the operator namespace for a tenant KbsConfig: %v", gotConfigMap.Annotations)
	}

	gotDeployment := &appsv1.Deployment{}
	err = fakeClient.Get(context.Background(), client.ObjectKey{
		Name:      KbsDeploymentName,
		Namespace: testOperatorNamespace,
	}, gotDeployment)
	if !k8serrors.IsNotFound(err) {
		t.Fatalf("expected no KBS deployment in the operator namespace, got err=%v", err)
	}

	gotKbsConfig := &confidentialcontainersorgv1alpha1.KbsConfig{}
	if err := fakeClient.Get(context.Background(), client.ObjectKey{
		Name:      tenantKbsConfig.Name,
		Namespace: tenantKbsConfig.Namespace,
	}, gotKbsConfig); err != nil {
		t.Fatalf("failed to get tenant KbsConfig: %v", err)
	}
	if contains(gotKbsConfig.Finalizers, KbsFinalizerName) {
		t.Fatal("controller added its finalizer to a KbsConfig outside the operator namespace")
	}
}

func TestCreateSecretVolumeRejectsCrossNamespaceAccess(t *testing.T) {
	scheme := newResourceAccessScheme(t)

	kbsConfig := &confidentialcontainersorgv1alpha1.KbsConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "tenant-kbs-config",
			Namespace: testTenantNamespace,
		},
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "operator-secret",
			Namespace: testOperatorNamespace,
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(secret, kbsConfig).
		Build()

	r := &KbsConfigReconciler{
		Client:    fakeClient,
		Scheme:    scheme,
		Recorder:  &events.FakeRecorder{},
		kbsConfig: kbsConfig,
		log:       logr.Discard(),
		// Simulate a caller that forgot to scope access to the KbsConfig
		// namespace.
		namespace: testOperatorNamespace,
	}

	_, err := r.createSecretVolume(context.Background(), "auth-secret", secret.Name)
	if err == nil {
		t.Fatal("expected createSecretVolume to reject cross-namespace access")
	}
	if !strings.Contains(err.Error(), "does not match operator namespace") {
		t.Fatalf("expected a namespace mismatch error, got: %v", err)
	}
}
