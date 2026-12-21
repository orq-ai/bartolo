// Copied into the output module for an isolated control-plane test.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestOperator(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	useExisting := false
	env := &envtest.Environment{UseExistingCluster: &useExisting, CRDDirectoryPaths: []string{"deploy/crds.yaml"}, ErrorIfCRDPathMissing: true}
	config, err := env.Start()
	check(err)
	defer func() { check(env.Stop()) }()
	ctx := t.Context()
	k, err := client.New(config, client.Options{})
	check(err)
	// Apply only the generated RBAC and validate the Deployment, with no
	// container runtime, image pulls, kubeconfig or real cluster required.
	b, err := os.ReadFile("deploy/controller.yaml")
	check(err)
	dec := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(b), 4096)
	for {
		obj := &unstructured.Unstructured{}
		if err := dec.Decode(obj); err == io.EOF {
			break
		} else {
			check(err)
		}
		obj.SetNamespace("default")
		check(k.Create(ctx, obj))
	}
	u, err := env.AddUser(envtest.User{Name: "system:serviceaccount:default:shelf-operator", Groups: []string{"system:serviceaccounts", "system:serviceaccounts:default"}}, config)
	check(err)
	limited, err := client.New(u.Config(), client.Options{})
	check(err)
	secrets := &unstructured.UnstructuredList{}
	secrets.SetAPIVersion("v1")
	secrets.SetKind("SecretList")
	if err := limited.List(ctx, secrets, client.InNamespace("default")); !apierrors.IsForbidden(err) {
		t.Fatalf("expected operator user to lack access to Secrets, got %v", err)
	}
	kube, err := u.KubeConfig()
	check(err)
	filename := filepath.Join(t.TempDir(), "kubeconfig")
	check(os.WriteFile(filename, kube, 0600))

	var mu sync.Mutex
	var creates, updates, deletes, attempts int
	var prevKey string
	books := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id := strings.TrimPrefix(r.URL.Path, "/books/")
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "POST" {
			attempts++
			key := r.Header.Get("Idempotency-Key")
			if key == "" {
				t.Error("missing key")
			}
			if attempts == 1 {
				prevKey = key
				http.Error(w, "confidential details", 503)
				return
			}
			if attempts == 2 && key != prevKey {
				t.Error("retry changed the persisted creation key")
			}
			if attempts == 3 && key == prevKey {
				t.Error("external deletion reused the previous key")
			}
			creates++
			id = fmt.Sprint(creates)
			books[id] = map[string]any{"id": id}
		}
		book := books[id]
		if book == nil {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case "POST", "PATCH":
			if r.Method == "PATCH" {
				updates++
			}
			if err := json.NewDecoder(r.Body).Decode(&book); err != nil {
				t.Error(err)
			}
			if details, ok := book["details"].(map[string]any); ok {
				details["illustrated"] = true
			}
		case "DELETE":
			deletes++
			delete(books, id)
			w.WriteHeader(204)
			return
		case "GET":
		default:
			t.Error(r.Method)
		}
		if err := json.NewEncoder(w).Encode(book); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	runCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(runCtx, "./manager")
	cmd.Env = append(os.Environ(), "KUBECONFIG="+filename, "WATCH_NAMESPACE=default", "SHELF_BASE_URL="+srv.URL, "PROBE_ADDRESS=0")
	var log bytes.Buffer
	cmd.Stdout = &log
	cmd.Stderr = &log
	check(cmd.Start())
	defer func() {
		cancel()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
		if strings.Contains(log.String(), "confidential details") {
			t.Error("API body was logged")
		}
	}()

	wait := func(what string, ok func() bool) {
		t.Helper()
		until := time.Now().Add(25 * time.Second)
		for time.Now().Before(until) {
			if ok() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("timeout waiting for %s", what)
	}
	book := func(name string) *unstructured.Unstructured {
		obj := resourceObject("Book")
		obj.SetNamespace("default")
		obj.SetName(name)
		obj.Object["spec"] = map[string]any{"parameters": map[string]any{"title": "Initial", "edition": "paperback", "details": map[string]any{"pageCount": int64(12)}, "access": map[string]any{"kind": "member", "memberId": "42"}}}
		return obj
	}
	bad := book("bad")
	check(unstructured.SetNestedField(bad.Object, int64(0), "spec", "parameters", "details", "pageCount"))
	if err := k.Create(ctx, bad); !apierrors.IsInvalid(err) {
		t.Fatalf("invalid CR accepted: %v", err)
	}
	bad = book("invalid-union")
	unstructured.RemoveNestedField(bad.Object, "spec", "parameters", "access", "memberId")
	check(k.Create(ctx, bad))
	wait("invalid discriminated union", func() bool {
		check(k.Get(ctx, client.ObjectKeyFromObject(bad), bad))
		return priorReason(bad) == "InvalidSpec"
	})
	check(k.Delete(ctx, bad))
	obj := book("one")
	check(k.Create(ctx, obj))
	key := client.ObjectKeyFromObject(obj)
	ready := func(id string) {
		t.Helper()
		wait("Ready "+id, func() bool {
			check(k.Get(ctx, key, obj))
			got, _, _ := unstructured.NestedString(obj.Object, "status", "id")
			observed, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
			return id == got && condition(obj)["status"] == "True" && observed == obj.GetGeneration()
		})
	}
	ready("1")
	immutable := obj.DeepCopy()
	check(unstructured.SetNestedField(immutable.Object, "hardcover", "spec", "parameters", "edition"))
	if err := k.Update(ctx, immutable); !apierrors.IsInvalid(err) {
		t.Fatalf("immutable change accepted: %v", err)
	}
	removed := obj.DeepCopy()
	unstructured.RemoveNestedField(removed.Object, "spec", "parameters", "edition")
	if err := k.Update(ctx, removed); !apierrors.IsInvalid(err) {
		t.Fatalf("immutable property removal accepted: %v", err)
	}
	check(unstructured.SetNestedField(obj.Object, "Updated", "spec", "parameters", "title"))
	check(k.Update(ctx, obj))
	ready("1")
	mu.Lock()
	books["1"]["title"] = "External edit"
	mu.Unlock()
	wait("drift correction", func() bool { mu.Lock(); defer mu.Unlock(); return books["1"]["title"] == "Updated" })
	mu.Lock()
	delete(books, "1")
	mu.Unlock()
	ready("2")
	check(k.Delete(ctx, obj))
	wait("deletion after cleanup", func() bool { return apierrors.IsNotFound(k.Get(ctx, key, obj)) })
	obj = book("retained")
	check(unstructured.SetNestedField(obj.Object, "Retain", "spec", "deletionPolicy"))
	key = client.ObjectKeyFromObject(obj)
	check(k.Create(ctx, obj))
	ready("3")
	check(k.Delete(ctx, obj))
	wait("retained resource finalization", func() bool { return apierrors.IsNotFound(k.Get(ctx, key, obj)) })
	mu.Lock()
	defer mu.Unlock()
	if creates != 3 || updates != 2 || deletes != 1 || books["3"] == nil || len(books) != 1 {
		t.Fatalf("create=%d update=%d delete=%d remaining=%v", creates, updates, deletes, books)
	}
}
