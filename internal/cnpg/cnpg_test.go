package cnpg

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/shanurwan/cnpg-restore-check/api/v1alpha1"
)

func rc() *v1alpha1.RestoreCheck {
	return &v1alpha1.RestoreCheck{
		ObjectMeta: metav1.ObjectMeta{Name: "nightly", Namespace: "drills"},
		Spec: v1alpha1.RestoreCheckSpec{
			Source: v1alpha1.SourceSpec{ObjectStoreName: "prod-readonly", ServerName: "pg-main"},
		},
	}
}

func TestBuildClusterNeverArchivesOrBacksUp(t *testing.T) {
	r := rc()
	r.Spec.Target = &v1alpha1.TargetSpec{TargetTime: "2026-11-15T00:00:00Z"}
	r.Spec.Cluster.Parameters = map[string]string{"max_connections": "200"}
	r.Spec.Cluster.ServiceAccountAnnotations = map[string]string{"iam.gke.io/gcp-service-account": "restore@p.iam.gserviceaccount.com"}
	u, err := BuildCluster(r, "nightly-x")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"plugins", "backup", "replica"} {
		if _, found, _ := unstructured.NestedFieldNoCopy(u.Object, "spec", k); found {
			t.Errorf("spec.%s must not be set on a restore-check cluster", k)
		}
	}
	src, _, _ := unstructured.NestedString(u.Object, "spec", "bootstrap", "recovery", "source")
	ext, _, _ := unstructured.NestedSlice(u.Object, "spec", "externalClusters")
	if len(ext) != 1 || ext[0].(map[string]any)["name"] != src {
		t.Fatalf("recovery source %q must match the only external cluster: %v", src, ext)
	}
	params := ext[0].(map[string]any)["plugin"].(map[string]any)["parameters"].(map[string]any)
	if params["barmanObjectName"] != "prod-readonly" || params["serverName"] != "pg-main" {
		t.Errorf("unexpected plugin parameters %v", params)
	}
	tt, _, _ := unstructured.NestedString(u.Object, "spec", "bootstrap", "recovery", "recoveryTarget", "targetTime")
	if tt != "2026-11-15T00:00:00Z" {
		t.Errorf("targetTime = %q", tt)
	}
	mc, _, _ := unstructured.NestedString(u.Object, "spec", "postgresql", "parameters", "max_connections")
	if mc != "200" {
		t.Errorf("max_connections = %q", mc)
	}
	sa, _, _ := unstructured.NestedString(u.Object, "spec", "serviceAccountTemplate", "metadata", "annotations", "iam.gke.io/gcp-service-account")
	if sa != "restore@p.iam.gserviceaccount.com" {
		t.Errorf("service account annotation = %q", sa)
	}
	if u.GetLabels()[LabelRestoreCheck] != "nightly" || u.GetLabels()[LabelManagedBy] != ManagedByValue {
		t.Errorf("labels = %v", u.GetLabels())
	}
}

func TestBuildClusterDefaultsAndResources(t *testing.T) {
	r := rc()
	r.Spec.Cluster.Resources = corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1Gi")},
	}
	u, err := BuildCluster(r, "n")
	if err != nil {
		t.Fatal(err)
	}
	size, _, _ := unstructured.NestedString(u.Object, "spec", "storage", "size")
	if size != "10Gi" {
		t.Errorf("default storage size = %q", size)
	}
	if _, found, _ := unstructured.NestedFieldNoCopy(u.Object, "spec", "bootstrap", "recovery", "recoveryTarget"); found {
		t.Error("no recoveryTarget expected for the default latest target")
	}
	mem, _, _ := unstructured.NestedString(u.Object, "spec", "resources", "requests", "memory")
	if mem != "1Gi" {
		t.Errorf("memory request = %q", mem)
	}
	if err := unstructured.SetNestedField(u.Object, "x", "spec", "probe"); err != nil {
		t.Fatalf("built object must be valid JSON-compatible data: %v", err)
	}
}

func TestBuildClusterRejectsTwoTargets(t *testing.T) {
	r := rc()
	r.Spec.Target = &v1alpha1.TargetSpec{BackupID: "b1", TargetImmediate: true}
	if _, err := BuildCluster(r, "n"); err == nil {
		t.Fatal("expected an error for two recovery targets")
	}
}

func TestBuildClusterImageCatalogRef(t *testing.T) {
	group := ClusterGVK.Group
	for _, kind := range []string{"ClusterImageCatalog", "ImageCatalog"} {
		t.Run(kind, func(t *testing.T) {
			r := rc()
			r.Spec.Cluster.ImageCatalogRef = &v1alpha1.ImageCatalogRef{
				APIGroup: group,
				Kind:     kind,
				Name:     "postgresql-global",
				Major:    18,
			}
			u, err := BuildCluster(r, "nightly-cat")
			if err != nil {
				t.Fatal(err)
			}
			if _, found, _ := unstructured.NestedFieldNoCopy(u.Object, "spec", "imageName"); found {
				t.Error("spec.imageName must not be set when imageCatalogRef is used")
			}
			for _, k := range []string{"plugins", "backup", "replica"} {
				if _, found, _ := unstructured.NestedFieldNoCopy(u.Object, "spec", k); found {
					t.Errorf("spec.%s must not be set on a restore-check cluster", k)
				}
			}
			gotGroup, _, _ := unstructured.NestedString(u.Object, "spec", "imageCatalogRef", "apiGroup")
			gotKind, _, _ := unstructured.NestedString(u.Object, "spec", "imageCatalogRef", "kind")
			gotName, _, _ := unstructured.NestedString(u.Object, "spec", "imageCatalogRef", "name")
			gotMajor, found, err := unstructured.NestedInt64(u.Object, "spec", "imageCatalogRef", "major")
			if err != nil || !found {
				t.Fatalf("spec.imageCatalogRef.major missing or invalid: found=%v err=%v", found, err)
			}
			if gotGroup != group || gotKind != kind || gotName != "postgresql-global" || gotMajor != 18 {
				t.Fatalf("got imageCatalogRef = (%q, %q, %q, %d)", gotGroup, gotKind, gotName, gotMajor)
			}
			_ = u.DeepCopy()
			if err := unstructured.SetNestedField(u.Object, "x", "spec", "probe"); err != nil {
				t.Fatalf("built object must be valid JSON-compatible data: %v", err)
			}
		})
	}

	r := rc()
	r.Spec.Cluster.ImageName = "ghcr.io/cloudnative-pg/postgresql:18"
	u, err := BuildCluster(r, "nightly-img")
	if err != nil {
		t.Fatal(err)
	}
	if got, _, _ := unstructured.NestedString(u.Object, "spec", "imageName"); got != r.Spec.Cluster.ImageName {
		t.Errorf("imageName = %q, want %q", got, r.Spec.Cluster.ImageName)
	}
	if _, found, _ := unstructured.NestedFieldNoCopy(u.Object, "spec", "imageCatalogRef"); found {
		t.Error("spec.imageCatalogRef must not be set when only imageName is set")
	}
}

func cluster(name string, labels map[string]string, plugins ...map[string]any) unstructured.Unstructured {
	u := NewCluster()
	u.SetName(name)
	u.SetLabels(labels)
	var ps []any
	for _, p := range plugins {
		ps = append(ps, p)
	}
	if ps != nil {
		u.Object["spec"] = map[string]any{"plugins": ps}
	}
	return *u
}

func TestObjectStoreWriters(t *testing.T) {
	writer := map[string]any{"name": PluginName, "isWALArchiver": true, "parameters": map[string]any{"barmanObjectName": "prod"}}
	disabled := map[string]any{"name": PluginName, "enabled": false, "parameters": map[string]any{"barmanObjectName": "prod"}}
	other := map[string]any{"name": "other.plugin", "parameters": map[string]any{"barmanObjectName": "prod"}}
	clusters := []unstructured.Unstructured{
		cluster("pg-main", nil, writer),
		cluster("pg-off", nil, disabled),
		cluster("pg-other", nil, other),
		cluster("ours", map[string]string{LabelManagedBy: ManagedByValue}, writer),
		cluster("plain", nil),
	}
	got := ObjectStoreWriters(clusters, "prod")
	if len(got) != 1 || got[0] != "pg-main" {
		t.Fatalf("writers = %v, want [pg-main]", got)
	}
	if got := ObjectStoreWriters(clusters, "readonly"); len(got) != 0 {
		t.Fatalf("writers of an unused store = %v", got)
	}
}

func TestIsReady(t *testing.T) {
	u := NewCluster()
	if IsReady(u) {
		t.Fatal("no status is not ready")
	}
	u.Object["status"] = map[string]any{"conditions": []any{
		map[string]any{"type": "Ready", "status": "False"},
	}}
	if IsReady(u) {
		t.Fatal("Ready=False is not ready")
	}
	u.Object["status"] = map[string]any{"conditions": []any{
		map[string]any{"type": "Ready", "status": "True"},
	}}
	if !IsReady(u) {
		t.Fatal("Ready=True is ready")
	}
}

func TestRecoveringFrom(t *testing.T) {
	ours := recoveryCluster("nightly-20261120-010000", "prod", "")
	ours.SetLabels(map[string]string{LabelManagedBy: ManagedByValue})
	legacy := recoveryCluster("pg-legacy", "prod", "")
	legacy.Object["spec"].(map[string]any)["externalClusters"] = []any{
		map[string]any{"name": "origin", "barmanObjectStore": map[string]any{"destinationPath": "s3://prod"}},
	}
	clusters := []unstructured.Unstructured{
		*recoveryCluster("pg-restoring", "prod", ""),
		*recoveryCluster("pg-restored", "prod", "pg-restored-1"),
		*recoveryCluster("pg-elsewhere", "staging", ""),
		*ours,
		*legacy,
		cluster("plain", nil),
	}
	got := RecoveringFrom(clusters, "prod")
	if len(got) != 1 || got[0] != "pg-restoring" {
		t.Fatalf("recovering = %v, want [pg-restoring]", got)
	}
	if got := RecoveringFrom(clusters, "unrelated"); len(got) != 0 {
		t.Fatalf("a store that is not the recovery source = %v", got)
	}
}

// recoveryCluster returns a Cluster bootstrapping by recovery from store,
// with currentPrimary set when primary is not empty.
func recoveryCluster(name, store, primary string) *unstructured.Unstructured {
	u := NewCluster()
	u.SetName(name)
	u.Object["spec"] = map[string]any{
		"bootstrap": map[string]any{"recovery": map[string]any{"source": "origin"}},
		"externalClusters": []any{
			map[string]any{"name": "other", "plugin": map[string]any{"name": PluginName,
				"parameters": map[string]any{"barmanObjectName": "unrelated"}}},
			map[string]any{"name": "origin", "plugin": map[string]any{"name": PluginName,
				"parameters": map[string]any{"barmanObjectName": store, "serverName": "pg-main"}}},
		},
	}
	if primary != "" {
		u.Object["status"] = map[string]any{"currentPrimary": primary}
	}
	return u
}

func TestBootstrapFailure(t *testing.T) {
	failed := corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error"}}
	ok := corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0, Reason: "Completed"}}
	backoff := corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}
	running := corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	pod := func(container string, restarts int32, state, last corev1.ContainerState) corev1.Pod {
		return corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "rc-1"},
			Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{
				Name: container, RestartCount: restarts, State: state, LastTerminationState: last,
			}}},
		}
	}
	for _, tc := range []struct {
		name   string
		pod    corev1.Pod
		want   bool
		detail string
	}{
		{"waiting after the last allowed retry", pod(BootstrapContainer, 6, backoff, failed), true, "exit code 1, Error"},
		{"terminated after the last allowed retry", pod(BootstrapContainer, 6, failed, corev1.ContainerState{}), true, "exit code 1, Error"},
		{"retries left", pod(BootstrapContainer, 5, backoff, failed), false, ""},
		{"an attempt is running", pod(BootstrapContainer, 6, running, failed), false, ""},
		{"succeeded after retries", pod(BootstrapContainer, 6, ok, failed), false, ""},
		{"another init container", pod("bootstrap-controller", 6, backoff, failed), false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name, restarts, detail, found := BootstrapFailure([]corev1.Pod{tc.pod}, 6)
			if found != tc.want {
				t.Fatalf("found = %v, want %v", found, tc.want)
			}
			if found && (name != "rc-1" || restarts != 6 || detail != tc.detail) {
				t.Fatalf("got %q, %d, %q", name, restarts, detail)
			}
		})
	}
}
