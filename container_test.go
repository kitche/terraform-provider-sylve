package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestContainerTaskLifecycle(t *testing.T) {
	var create map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/container":
			if err := json.NewDecoder(r.Body).Decode(&create); err != nil {
				t.Fatal(err)
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"status":"success","data":{"taskId":42,"ocId":301,"action":"create","outcome":"queued"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/tasks/lifecycle/42":
			_, _ = w.Write([]byte(`{"status":"success","data":{"id":42,"guestType":"container","guestId":301,"action":"create","status":"success","error":""}}`))
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	client, err := newClient(clientConfig{Endpoint: server.URL, Token: "test-token", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	resource := containerResource{client: client}
	input := map[string]any{"ocId": int64(301), "name": "web", "image": "docker.io/library/nginx:latest"}
	if err := resource.startTask(context.Background(), http.MethodPost, "/container", "create", input, 301); err != nil {
		t.Fatal(err)
	}
	if create["name"] != "web" || create["ocId"] != float64(301) {
		t.Fatalf("create body = %#v", create)
	}
}

func TestCurrentContainerSpecCanonicalizesEnvironment(t *testing.T) {
	detail := containerDetail{
		Name: "web", Image: "example/web:latest", OS: "linux", Restart: "no", StopTimeout: 10,
		Env: []containerEnv{{Name: "ZED", Value: "last"}, {Name: "ALPHA", Value: "first"}},
	}
	got := currentSpec(detail)
	want := []containerEnv{{Name: "ALPHA", Value: "first"}, {Name: "ZED", Value: "last"}}
	if !reflect.DeepEqual(got.Env, want) {
		t.Fatalf("environment = %#v, want %#v", got.Env, want)
	}
	if got.Command == nil || got.Ports == nil || got.Mounts == nil || got.Annotations == nil {
		t.Fatalf("nil collection in canonical spec: %#v", got)
	}
}

func TestContainerMissing(t *testing.T) {
	if !containerMissing(&apiError{code: http.StatusNotFound, message: "container_not_found"}) {
		t.Fatal("container_not_found was not recognized")
	}
	if containerMissing(&apiError{code: http.StatusNotFound, message: "vm_not_found"}) {
		t.Fatal("wrong guest error was recognized")
	}
}

func testContainerModel() containerModel {
	return containerModel{
		OCID: types.Int64Value(301), Name: types.StringValue("web-1"), Pool: types.StringValue("zroot"),
		Image: types.StringValue("docker.io/library/nginx:latest"), OS: types.StringValue("linux"),
		Command: emptyStringList(), Entrypoint: emptyStringList(), WorkDir: types.StringValue(""), User: types.StringValue(""),
		Hostname: types.StringValue(""), Env: emptyStringMap, Network: types.StringValue("default"), IP: types.StringValue(""),
		Ports: emptyObjectList(containerPortAttrTypes), Mounts: emptyObjectList(containerMountAttrTypes), Restart: types.StringValue("unless-stopped"),
		RestartRetries: types.Int64Value(0), StopTimeout: types.Int64Value(10), Annotations: emptyStringMap,
		ExtraHosts: emptyStringList(), ShmSize: types.StringValue(""), Cores: types.Int64Value(0), Memory: types.Int64Value(0),
		StartOrder: types.Int64Value(0), WebPort: types.Int64Value(0),
	}
}

func TestContainerValidationMatchesSylveContract(t *testing.T) {
	model := testContainerModel()
	if err := model.validate(context.Background()); err != nil {
		t.Fatalf("valid model: %v", err)
	}

	model.Name = types.StringValue("invalid_name")
	if err := model.validate(context.Background()); err == nil {
		t.Fatal("expected underscore in container name to be rejected")
	}

	model = testContainerModel()
	ports, diagnostics := types.ListValueFrom(context.Background(), types.ObjectType{AttrTypes: containerPortAttrTypes}, []containerPortModel{{
		Protocol: types.StringValue("tcp"), HostIP: types.StringValue(""), HostPort: types.Int64Value(65537), ContainerPort: types.Int64Value(80),
	}})
	if diagnostics.HasError() {
		t.Fatalf("construct ports: %v", diagnostics)
	}
	model.Ports = ports
	if err := model.validate(context.Background()); err == nil {
		t.Fatal("expected overflowing host port to be rejected before uint16 conversion")
	}
}

func TestReadContainerInitializesLifecycleOnlyDefaults(t *testing.T) {
	var model containerModel
	diagnostics := model.readContainer(context.Background(), containerDetail{OCID: 301, Name: "web-1"})
	if diagnostics.HasError() {
		t.Fatalf("read container: %v", diagnostics)
	}
	if model.StartAfter.IsNull() || model.StartAfter.ValueBool() {
		t.Fatalf("start_after_create = %#v, want false", model.StartAfter)
	}
	if model.DeleteVolumes.IsNull() || model.DeleteVolumes.ValueBool() {
		t.Fatalf("delete_volumes_on_destroy = %#v, want false", model.DeleteVolumes)
	}
}
