package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	datasourceschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	resourceschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.ResourceWithConfigure     = (*containerResource)(nil)
	_ resource.ResourceWithImportState   = (*containerResource)(nil)
	_ datasource.DataSourceWithConfigure = (*containerDataSource)(nil)

	containerPortAttrTypes = map[string]attr.Type{
		"protocol": types.StringType, "host_ip": types.StringType,
		"host_port": types.Int64Type, "container_port": types.Int64Type,
	}
	containerMountAttrTypes = map[string]attr.Type{
		"type": types.StringType, "source": types.StringType, "target": types.StringType,
		"read_only": types.BoolType, "guid": types.StringType, "owner": types.StringType, "mode": types.StringType,
	}
	emptyStringMap   = types.MapValueMust(types.StringType, map[string]attr.Value{})
	containerName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`)
	containerEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	containerVol     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	containerOwner   = regexp.MustCompile(`^[0-9]+:[0-9]+$`)
	containerMode    = regexp.MustCompile(`^[0-7]{3,4}$`)
	containerAnno    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	containerHost    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)
	containerSize    = regexp.MustCompile(`^[0-9]+[KkMmGg]?[Bb]?$`)
)

type containerResource struct{ client *sylveClient }
type containerDataSource struct{ client *sylveClient }

type containerModel struct {
	OCID            types.Int64   `tfsdk:"oc_id"`
	Name            types.String  `tfsdk:"name"`
	Title           types.String  `tfsdk:"title"`
	Description     types.String  `tfsdk:"description"`
	Pool            types.String  `tfsdk:"pool"`
	Image           types.String  `tfsdk:"image"`
	OS              types.String  `tfsdk:"os"`
	Command         types.List    `tfsdk:"command"`
	Entrypoint      types.List    `tfsdk:"entrypoint"`
	WorkDir         types.String  `tfsdk:"work_dir"`
	User            types.String  `tfsdk:"user"`
	Hostname        types.String  `tfsdk:"hostname"`
	Env             types.Map     `tfsdk:"environment"`
	Network         types.String  `tfsdk:"network"`
	IP              types.String  `tfsdk:"ip"`
	Ports           types.List    `tfsdk:"ports"`
	Mounts          types.List    `tfsdk:"mounts"`
	Restart         types.String  `tfsdk:"restart"`
	RestartRetries  types.Int64   `tfsdk:"restart_retries"`
	StopTimeout     types.Int64   `tfsdk:"stop_timeout"`
	Annotations     types.Map     `tfsdk:"annotations"`
	ExtraHosts      types.List    `tfsdk:"extra_hosts"`
	ShmSize         types.String  `tfsdk:"shm_size"`
	Cores           types.Int64   `tfsdk:"cores"`
	Memory          types.Int64   `tfsdk:"memory_bytes"`
	StartAtBoot     types.Bool    `tfsdk:"start_at_boot"`
	StartOrder      types.Int64   `tfsdk:"start_order"`
	StartAfter      types.Bool    `tfsdk:"start_after_create"`
	WebPort         types.Int64   `tfsdk:"web_port"`
	WebHTTPS        types.Bool    `tfsdk:"web_https"`
	CatalogApp      types.String  `tfsdk:"catalog_app"`
	Stack           types.String  `tfsdk:"stack"`
	StackTitle      types.String  `tfsdk:"stack_title"`
	Service         types.String  `tfsdk:"service"`
	DeleteVolumes   types.Bool    `tfsdk:"delete_volumes_on_destroy"`
	Identity        types.String  `tfsdk:"identity"`
	RuntimeState    types.String  `tfsdk:"runtime_state"`
	RuntimeID       types.String  `tfsdk:"runtime_id"`
	CPUUsage        types.Float64 `tfsdk:"cpu_usage"`
	MemoryUsage     types.Float64 `tfsdk:"memory_usage"`
	UpdateDigest    types.String  `tfsdk:"update_digest"`
	CreationPending types.Bool    `tfsdk:"creation_pending"`
	CreatedAt       types.String  `tfsdk:"created_at"`
	UpdatedAt       types.String  `tfsdk:"updated_at"`
}

type containerPortModel struct {
	Protocol      types.String `tfsdk:"protocol"`
	HostIP        types.String `tfsdk:"host_ip"`
	HostPort      types.Int64  `tfsdk:"host_port"`
	ContainerPort types.Int64  `tfsdk:"container_port"`
}

type containerMountModel struct {
	Type     types.String `tfsdk:"type"`
	Source   types.String `tfsdk:"source"`
	Target   types.String `tfsdk:"target"`
	ReadOnly types.Bool   `tfsdk:"read_only"`
	GUID     types.String `tfsdk:"guid"`
	Owner    types.String `tfsdk:"owner"`
	Mode     types.String `tfsdk:"mode"`
}

type containerEnv struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type containerPort struct {
	Protocol      string `json:"protocol"`
	HostIP        string `json:"hostIp,omitempty"`
	HostPort      uint16 `json:"hostPort"`
	ContainerPort uint16 `json:"containerPort"`
}

type containerMount struct {
	Type     string `json:"type"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
	GUID     string `json:"guid,omitempty"`
	Owner    string `json:"owner,omitempty"`
	Mode     string `json:"mode,omitempty"`
}

type containerNetwork struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

type containerRuntime struct {
	State      string    `json:"state"`
	ExitCode   int       `json:"exitCode"`
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt"`
	IPs        []string  `json:"ips"`
	MACs       []string  `json:"macs"`
}

type containerSpec struct {
	Name           string            `json:"name,omitempty"`
	Image          string            `json:"image"`
	OS             string            `json:"os"`
	Command        []string          `json:"command"`
	Entrypoint     []string          `json:"entrypoint"`
	WorkDir        string            `json:"workDir"`
	User           string            `json:"user"`
	Hostname       string            `json:"hostname"`
	Env            []containerEnv    `json:"env"`
	Network        string            `json:"network"`
	IP             string            `json:"ip"`
	Ports          []containerPort   `json:"ports"`
	Mounts         []containerMount  `json:"mounts"`
	Restart        string            `json:"restart"`
	RestartRetries uint              `json:"restartRetries"`
	StopTimeout    uint              `json:"stopTimeout"`
	Annotations    map[string]string `json:"annotations"`
	ExtraHosts     []string          `json:"extraHosts"`
	ShmSize        string            `json:"shmSize"`
}

type containerDetail struct {
	ID              uint              `json:"id"`
	OCID            uint              `json:"ocId"`
	Name            string            `json:"name"`
	Title           string            `json:"title"`
	Description     string            `json:"description"`
	Pool            string            `json:"pool"`
	Image           string            `json:"image"`
	OS              string            `json:"os"`
	Command         []string          `json:"command"`
	Entrypoint      []string          `json:"entrypoint"`
	WorkDir         string            `json:"workDir"`
	User            string            `json:"user"`
	Hostname        string            `json:"hostname"`
	Env             []containerEnv    `json:"env"`
	Network         *containerNetwork `json:"network"`
	IP              string            `json:"ip"`
	Ports           []containerPort   `json:"ports"`
	Mounts          []containerMount  `json:"mounts"`
	Cores           uint              `json:"cores"`
	Memory          uint64            `json:"memory"`
	Restart         string            `json:"restart"`
	RestartRetries  uint              `json:"restartRetries"`
	StopTimeout     uint              `json:"stopTimeout"`
	Annotations     map[string]string `json:"annotations"`
	ExtraHosts      []string          `json:"extraHosts"`
	ShmSize         string            `json:"shmSize"`
	StartAtBoot     bool              `json:"startAtBoot"`
	StartOrder      int               `json:"startOrder"`
	WebPort         uint16            `json:"webPort"`
	WebHTTPS        bool              `json:"webHttps"`
	CatalogApp      string            `json:"catalogApp"`
	Stack           string            `json:"stack"`
	StackTitle      string            `json:"stackTitle"`
	Service         string            `json:"service"`
	UpdateDigest    string            `json:"updateDigest"`
	RuntimeID       string            `json:"runtimeId"`
	CreationPending bool              `json:"creationPending"`
	CreatedAt       time.Time         `json:"createdAt"`
	UpdatedAt       time.Time         `json:"updatedAt"`
	Runtime         *containerRuntime `json:"runtime"`
	CPUUsage        float64           `json:"cpuUsage"`
	MemoryUsage     float64           `json:"memoryUsage"`
}

type containerTask struct {
	TaskID uint   `json:"taskId"`
	OCID   uint   `json:"ocId"`
	Action string `json:"action"`
}

func emptyStringList() types.List {
	return types.ListValueMust(types.StringType, []attr.Value{})
}

func emptyObjectList(objectTypes map[string]attr.Type) types.List {
	return types.ListValueMust(types.ObjectType{AttrTypes: objectTypes}, []attr.Value{})
}

func requiredReplaceString(description string) resourceschema.StringAttribute {
	return resourceschema.StringAttribute{Required: true, Description: description, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}}
}

func optionalReplaceString(description string) resourceschema.StringAttribute {
	return resourceschema.StringAttribute{Optional: true, Computed: true, Description: description, Default: stringdefault.StaticString(""), PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}}
}

func optionalReplaceInt(description string) resourceschema.Int64Attribute {
	return resourceschema.Int64Attribute{Optional: true, Computed: true, Description: description, Default: int64default.StaticInt64(0), PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}}
}

func optionalReplaceBool(description string) resourceschema.BoolAttribute {
	return resourceschema.BoolAttribute{Optional: true, Computed: true, Description: description, Default: booldefault.StaticBool(false), PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()}}
}

func (*containerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_container"
}

func (*containerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = resourceschema.Schema{
		Description: "Creates and manages a Sylve OCI container backed by Podman and a FreeBSD jail.",
		Attributes: map[string]resourceschema.Attribute{
			"oc_id":       resourceschema.Int64Attribute{Required: true, Description: "Unique Sylve container ID from 1 to 9999.", PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
			"name":        resourceschema.StringAttribute{Required: true, Description: "Container name. Changing it recreates the runtime while retaining volumes."},
			"title":       resourceschema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), Description: "Display title."},
			"description": resourceschema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), Description: "Display description."},
			"pool":        requiredReplaceString("ZFS pool holding container images and volumes."),
			"image":       resourceschema.StringAttribute{Required: true, Description: "OCI image reference."},
			"os":          resourceschema.StringAttribute{Required: true, Description: "Container image OS, such as linux or freebsd."},
			"command":     resourceschema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: listdefault.StaticValue(emptyStringList()), Description: "Container command arguments."},
			"entrypoint":  resourceschema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: listdefault.StaticValue(emptyStringList()), Description: "Container entrypoint arguments."},
			"work_dir":    resourceschema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("")},
			"user":        resourceschema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("")},
			"hostname":    resourceschema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("")},
			"environment": resourceschema.MapAttribute{Optional: true, Computed: true, Sensitive: true, ElementType: types.StringType, Default: mapdefault.StaticValue(emptyStringMap), Description: "Environment variables. Values are stored in Terraform state."},
			"network":     resourceschema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("default"), Description: "Sylve container network name, or host."},
			"ip":          resourceschema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), Description: "Optional static IP on the selected container network."},
			"ports": resourceschema.ListNestedAttribute{Optional: true, Computed: true, Default: listdefault.StaticValue(emptyObjectList(containerPortAttrTypes)), Description: "Published container ports.", NestedObject: resourceschema.NestedAttributeObject{Attributes: map[string]resourceschema.Attribute{
				"protocol": resourceschema.StringAttribute{Required: true}, "host_ip": resourceschema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("")},
				"host_port": resourceschema.Int64Attribute{Required: true}, "container_port": resourceschema.Int64Attribute{Required: true},
			}}},
			"mounts": resourceschema.ListNestedAttribute{Optional: true, Computed: true, Default: listdefault.StaticValue(emptyObjectList(containerMountAttrTypes)), Description: "Volume, dataset, or host-path mounts.", NestedObject: resourceschema.NestedAttributeObject{Attributes: map[string]resourceschema.Attribute{
				"type": resourceschema.StringAttribute{Required: true}, "source": resourceschema.StringAttribute{Required: true}, "target": resourceschema.StringAttribute{Required: true},
				"read_only": resourceschema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false)}, "guid": resourceschema.StringAttribute{Optional: true, Computed: true},
				"owner": resourceschema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("")}, "mode": resourceschema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("")},
			}}},
			"restart":                   resourceschema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("no"), Description: "Restart policy: no, always, or on-failure."},
			"restart_retries":           resourceschema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(0)},
			"stop_timeout":              resourceschema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(10), Description: "Graceful stop timeout in seconds."},
			"annotations":               resourceschema.MapAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: mapdefault.StaticValue(emptyStringMap)},
			"extra_hosts":               resourceschema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: listdefault.StaticValue(emptyStringList())},
			"shm_size":                  resourceschema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("")},
			"cores":                     resourceschema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(0), Description: "CPU core limit; zero means no explicit limit."},
			"memory_bytes":              resourceschema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(0), Description: "Memory limit in bytes; zero means no explicit limit."},
			"start_at_boot":             resourceschema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false)},
			"start_order":               resourceschema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(0)},
			"start_after_create":        optionalReplaceBool("Start the container after successful creation."),
			"web_port":                  optionalReplaceInt("Optional application web port metadata."),
			"web_https":                 optionalReplaceBool("Whether the application web port uses HTTPS."),
			"catalog_app":               optionalReplaceString("Catalog application ID associated with this container."),
			"stack":                     optionalReplaceString("Container stack identifier."),
			"stack_title":               optionalReplaceString("Container stack display title."),
			"service":                   optionalReplaceString("Service identifier within a stack."),
			"delete_volumes_on_destroy": resourceschema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), Description: "Destroy container volumes during deletion. Defaults to retaining them."},
			"identity":                  resourceschema.StringAttribute{Computed: true, Description: "Server record identity used to guard against OCID reuse."},
			"runtime_state":             resourceschema.StringAttribute{Computed: true}, "runtime_id": resourceschema.StringAttribute{Computed: true},
			"cpu_usage": resourceschema.Float64Attribute{Computed: true}, "memory_usage": resourceschema.Float64Attribute{Computed: true},
			"update_digest": resourceschema.StringAttribute{Computed: true}, "creation_pending": resourceschema.BoolAttribute{Computed: true},
			"created_at": resourceschema.StringAttribute{Computed: true}, "updated_at": resourceschema.StringAttribute{Computed: true},
		},
	}
}

func (r *containerResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*sylveClient)
	if !ok {
		resp.Diagnostics.AddError("Invalid Sylve client", fmt.Sprintf("Unexpected client type %T", req.ProviderData))
		return
	}
	r.client = client
}

func (m containerModel) apiPath() string {
	return "/container/" + strconv.FormatInt(m.OCID.ValueInt64(), 10)
}

func (c containerDetail) identity() string {
	return fmt.Sprintf("%d/%s", c.ID, c.CreatedAt.UTC().Format(time.RFC3339Nano))
}

func containerMissing(err error) bool { return guestMissing(err, "container") }

func (r *containerResource) get(ctx context.Context, m containerModel) (containerDetail, error) {
	var detail containerDetail
	if err := r.client.call(ctx, http.MethodGet, m.apiPath(), nil, &detail); err != nil {
		return detail, err
	}
	if detail.ID == 0 || detail.OCID != uint(m.OCID.ValueInt64()) || detail.Name == "" || detail.CreatedAt.IsZero() {
		return detail, fmt.Errorf("invalid container identity for OCID %d", m.OCID.ValueInt64())
	}
	if !m.Identity.IsNull() && !m.Identity.IsUnknown() && m.Identity.ValueString() != detail.identity() {
		return detail, fmt.Errorf("OCID %d points to a different Sylve record", detail.OCID)
	}
	return detail, nil
}

func stringsFromList(ctx context.Context, value types.List, target *[]string) diag.Diagnostics {
	if value.IsNull() {
		*target = []string{}
		return nil
	}
	return value.ElementsAs(ctx, target, false)
}

func stringsFromMap(ctx context.Context, value types.Map, target *map[string]string) diag.Diagnostics {
	if value.IsNull() {
		*target = map[string]string{}
		return nil
	}
	return value.ElementsAs(ctx, target, false)
}

func specFromModel(ctx context.Context, m containerModel) (containerSpec, diag.Diagnostics) {
	spec := containerSpec{Name: m.Name.ValueString(), Image: m.Image.ValueString(), OS: m.OS.ValueString(), WorkDir: m.WorkDir.ValueString(), User: m.User.ValueString(), Hostname: m.Hostname.ValueString(), Network: m.Network.ValueString(), IP: m.IP.ValueString(), Restart: m.Restart.ValueString(), RestartRetries: uint(m.RestartRetries.ValueInt64()), StopTimeout: uint(m.StopTimeout.ValueInt64()), ShmSize: m.ShmSize.ValueString()}
	var diags diag.Diagnostics
	diags.Append(stringsFromList(ctx, m.Command, &spec.Command)...)
	diags.Append(stringsFromList(ctx, m.Entrypoint, &spec.Entrypoint)...)
	diags.Append(stringsFromList(ctx, m.ExtraHosts, &spec.ExtraHosts)...)
	diags.Append(stringsFromMap(ctx, m.Annotations, &spec.Annotations)...)
	var env map[string]string
	diags.Append(stringsFromMap(ctx, m.Env, &env)...)
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value := env[name]
		spec.Env = append(spec.Env, containerEnv{Name: name, Value: value})
	}
	var ports []containerPortModel
	diags.Append(m.Ports.ElementsAs(ctx, &ports, false)...)
	for _, p := range ports {
		spec.Ports = append(spec.Ports, containerPort{Protocol: strings.ToLower(p.Protocol.ValueString()), HostIP: p.HostIP.ValueString(), HostPort: uint16(p.HostPort.ValueInt64()), ContainerPort: uint16(p.ContainerPort.ValueInt64())})
	}
	var mounts []containerMountModel
	diags.Append(m.Mounts.ElementsAs(ctx, &mounts, false)...)
	for _, mount := range mounts {
		spec.Mounts = append(spec.Mounts, containerMount{Type: mount.Type.ValueString(), Source: mount.Source.ValueString(), Target: filepath.Clean(mount.Target.ValueString()), ReadOnly: mount.ReadOnly.ValueBool(), GUID: mount.GUID.ValueString(), Owner: mount.Owner.ValueString(), Mode: mount.Mode.ValueString()})
	}
	return spec, diags
}

func (m containerModel) validate(ctx context.Context) error {
	if m.OCID.ValueInt64() < 1 || m.OCID.ValueInt64() > 9999 || !containerName.MatchString(m.Name.ValueString()) {
		return fmt.Errorf("use an oc_id from 1 to 9999 and a 1-63 character name containing letters, digits, or hyphens")
	}
	if strings.TrimSpace(m.Pool.ValueString()) == "" || strings.TrimSpace(m.Image.ValueString()) == "" || strings.ContainsAny(m.Image.ValueString(), " 	\n") {
		return fmt.Errorf("pool and image must not be empty, and image must not contain whitespace")
	}
	if !contains([]string{"freebsd", "linux"}, m.OS.ValueString()) {
		return fmt.Errorf("os must be linux or freebsd")
	}
	if m.WorkDir.ValueString() != "" && !filepath.IsAbs(m.WorkDir.ValueString()) || m.Hostname.ValueString() != "" && !containerName.MatchString(m.Hostname.ValueString()) {
		return fmt.Errorf("work_dir must be absolute and hostname must use the container name format")
	}
	if m.StartOrder.ValueInt64() < 0 || m.WebPort.ValueInt64() < 0 || m.WebPort.ValueInt64() > 65535 {
		return fmt.Errorf("start_order cannot be negative and web_port must be from 0 to 65535")
	}
	if m.Cores.ValueInt64() < 0 || m.Memory.ValueInt64() < 0 || m.RestartRetries.ValueInt64() < 0 || m.StopTimeout.ValueInt64() < 1 {
		return fmt.Errorf("cores, memory_bytes, and restart_retries cannot be negative; stop_timeout must be positive")
	}
	if !contains([]string{"no", "always", "on-failure", "unless-stopped"}, m.Restart.ValueString()) {
		return fmt.Errorf("restart must be no, always, on-failure, or unless-stopped")
	}
	if m.Restart.ValueString() != "on-failure" && m.RestartRetries.ValueInt64() != 0 {
		return fmt.Errorf("restart_retries is only valid with restart = on-failure")
	}
	var env map[string]string
	if diags := stringsFromMap(ctx, m.Env, &env); diags.HasError() {
		return fmt.Errorf("environment contains unknown or invalid values")
	}
	for name := range env {
		if !containerEnvName.MatchString(name) {
			return fmt.Errorf("invalid environment variable name %q", name)
		}
	}
	var ports []containerPortModel
	if diags := m.Ports.ElementsAs(ctx, &ports, false); diags.HasError() {
		return fmt.Errorf("ports contain unknown or invalid values")
	}
	usedPorts := map[string]bool{}
	for _, p := range ports {
		protocol := strings.ToLower(p.Protocol.ValueString())
		hostPort, containerPort := p.HostPort.ValueInt64(), p.ContainerPort.ValueInt64()
		if !contains([]string{"tcp", "udp"}, protocol) || hostPort < 1 || hostPort > 65535 || containerPort < 1 || containerPort > 65535 || (p.HostIP.ValueString() != "" && net.ParseIP(p.HostIP.ValueString()) == nil) {
			return fmt.Errorf("ports require protocol tcp or udp, ports from 1 to 65535, and a valid host_ip when set")
		}
		key := protocol + "/" + strconv.FormatInt(hostPort, 10)
		if usedPorts[key] {
			return fmt.Errorf("duplicate published host port %s", key)
		}
		usedPorts[key] = true
	}
	if m.Network.ValueString() == "host" && (m.IP.ValueString() != "" || len(ports) > 0) {
		return fmt.Errorf("host network cannot use a static ip or published ports")
	}
	var annotations map[string]string
	if diags := stringsFromMap(ctx, m.Annotations, &annotations); diags.HasError() {
		return fmt.Errorf("annotations contain unknown or invalid values")
	}
	for key, value := range annotations {
		if !containerAnno.MatchString(key) || strings.ContainsAny(value, "\n\r") {
			return fmt.Errorf("invalid annotation %q", key)
		}
	}
	var extraHosts []string
	if diags := stringsFromList(ctx, m.ExtraHosts, &extraHosts); diags.HasError() {
		return fmt.Errorf("extra_hosts contain unknown or invalid values")
	}
	for _, entry := range extraHosts {
		host, ip, ok := strings.Cut(entry, ":")
		if !ok || !containerHost.MatchString(host) || net.ParseIP(ip) == nil {
			return fmt.Errorf("invalid extra_hosts entry %q", entry)
		}
	}
	if m.ShmSize.ValueString() != "" && !containerSize.MatchString(m.ShmSize.ValueString()) {
		return fmt.Errorf("shm_size must be a number optionally followed by K, M, G, KB, MB, or GB")
	}
	var mounts []containerMountModel
	if diags := m.Mounts.ElementsAs(ctx, &mounts, false); diags.HasError() {
		return fmt.Errorf("mounts contain unknown or invalid values")
	}
	targets := map[string]bool{}
	for _, mount := range mounts {
		mountType, source := mount.Type.ValueString(), mount.Source.ValueString()
		target := filepath.Clean(mount.Target.ValueString())
		if !contains([]string{"volume", "dataset", "path"}, mountType) || source == "" || !filepath.IsAbs(mount.Target.ValueString()) || target == "/" || targets[target] {
			return fmt.Errorf("mounts require a unique non-root absolute target and type volume, dataset, or path")
		}
		targets[target] = true
		if mountType == "volume" && (!containerVol.MatchString(source) || mount.Owner.ValueString() != "" && !containerOwner.MatchString(mount.Owner.ValueString()) || mount.Mode.ValueString() != "" && !containerMode.MatchString(mount.Mode.ValueString())) {
			return fmt.Errorf("invalid volume name, owner, or mode for mount %q", source)
		}
		if mountType == "path" && !filepath.IsAbs(source) {
			return fmt.Errorf("path mount source must be absolute")
		}
	}
	if _, diags := specFromModel(ctx, m); diags.HasError() {
		return fmt.Errorf("container lists or maps contain unknown or invalid values")
	}
	return nil
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

func (r *containerResource) startTask(ctx context.Context, method, endpoint, action string, input any, ocid int64) error {
	var task containerTask
	if err := r.client.call(ctx, method, endpoint, input, &task); err != nil {
		return err
	}
	if task.OCID != uint(ocid) || task.Action != action {
		return fmt.Errorf("Sylve returned a mismatched container task")
	}
	return r.client.waitTask(ctx, int64(task.TaskID), "container", ocid, action)
}

func createRequest(m containerModel, spec containerSpec) map[string]any {
	return map[string]any{"ocId": m.OCID.ValueInt64(), "name": m.Name.ValueString(), "title": m.Title.ValueString(), "description": m.Description.ValueString(), "pool": m.Pool.ValueString(), "image": spec.Image, "os": spec.OS, "command": spec.Command, "entrypoint": spec.Entrypoint, "workDir": spec.WorkDir, "user": spec.User, "hostname": spec.Hostname, "env": spec.Env, "network": spec.Network, "ip": spec.IP, "ports": spec.Ports, "mounts": spec.Mounts, "restart": spec.Restart, "restartRetries": spec.RestartRetries, "stopTimeout": spec.StopTimeout, "annotations": spec.Annotations, "extraHosts": spec.ExtraHosts, "shmSize": spec.ShmSize, "cores": m.Cores.ValueInt64(), "memory": m.Memory.ValueInt64(), "startAtBoot": m.StartAtBoot.ValueBool(), "startOrder": m.StartOrder.ValueInt64(), "startAfterCreate": m.StartAfter.ValueBool(), "webPort": m.WebPort.ValueInt64(), "webHttps": m.WebHTTPS.ValueBool(), "catalogApp": m.CatalogApp.ValueString(), "stack": m.Stack.ValueString(), "stackTitle": m.StackTitle.ValueString(), "service": m.Service.ValueString()}
}

func (r *containerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m containerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := m.validate(ctx); err != nil {
		resp.Diagnostics.AddError("Invalid Sylve container configuration", err.Error())
		return
	}
	if _, err := r.get(ctx, m); !containerMissing(err) {
		if err != nil {
			resp.Diagnostics.AddError("Could not reserve Sylve OCID", err.Error())
		} else {
			resp.Diagnostics.AddError("Sylve OCID already exists", "Choose a free OCID or import the existing container.")
		}
		return
	}
	spec, diags := specFromModel(ctx, m)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.startTask(ctx, http.MethodPost, "/container", "create", createRequest(m, spec), m.OCID.ValueInt64()); err != nil {
		resp.Diagnostics.AddError("Could not create Sylve container", fmt.Sprintf("%s. Check Sylve lifecycle tasks and OCID %d before retrying.", err, m.OCID.ValueInt64()))
		return
	}
	detail, err := r.get(ctx, m)
	if err != nil {
		resp.Diagnostics.AddError("Could not read new Sylve container", err.Error())
		return
	}
	resp.Diagnostics.Append(m.readContainer(ctx, detail)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func currentSpec(c containerDetail) containerSpec {
	network := "host"
	if c.Network != nil {
		network = c.Network.Name
	}
	env := nonNil(c.Env)
	sort.Slice(env, func(i, j int) bool { return env[i].Name < env[j].Name })
	return containerSpec{Name: c.Name, Image: c.Image, OS: c.OS, Command: nonNil(c.Command), Entrypoint: nonNil(c.Entrypoint), WorkDir: c.WorkDir, User: c.User, Hostname: c.Hostname, Env: env, Network: network, IP: c.IP, Ports: nonNil(c.Ports), Mounts: nonNil(c.Mounts), Restart: c.Restart, RestartRetries: c.RestartRetries, StopTimeout: c.StopTimeout, Annotations: nonNilMap(c.Annotations), ExtraHosts: nonNil(c.ExtraHosts), ShmSize: c.ShmSize}
}

func nonNil[T any](value []T) []T {
	if value == nil {
		return []T{}
	}
	return value
}
func nonNilMap(value map[string]string) map[string]string {
	if value == nil {
		return map[string]string{}
	}
	return value
}

func (m *containerModel) readContainer(ctx context.Context, c containerDetail) diag.Diagnostics {
	var diags diag.Diagnostics
	if m.StartAfter.IsNull() || m.StartAfter.IsUnknown() {
		m.StartAfter = types.BoolValue(false)
	}
	if m.DeleteVolumes.IsNull() || m.DeleteVolumes.IsUnknown() {
		m.DeleteVolumes = types.BoolValue(false)
	}
	m.OCID = types.Int64Value(int64(c.OCID))
	m.Name = types.StringValue(c.Name)
	m.Title = types.StringValue(c.Title)
	m.Description = types.StringValue(c.Description)
	m.Pool = types.StringValue(c.Pool)
	m.Image = types.StringValue(c.Image)
	m.OS = types.StringValue(c.OS)
	m.Command, _ = types.ListValueFrom(ctx, types.StringType, nonNil(c.Command))
	m.Entrypoint, _ = types.ListValueFrom(ctx, types.StringType, nonNil(c.Entrypoint))
	m.WorkDir = types.StringValue(c.WorkDir)
	m.User = types.StringValue(c.User)
	m.Hostname = types.StringValue(c.Hostname)
	env := map[string]string{}
	for _, item := range c.Env {
		env[item.Name] = item.Value
	}
	var d diag.Diagnostics
	m.Env, d = types.MapValueFrom(ctx, types.StringType, env)
	diags.Append(d...)
	m.Network = types.StringValue("host")
	if c.Network != nil {
		m.Network = types.StringValue(c.Network.Name)
	}
	m.IP = types.StringValue(c.IP)
	portModels := make([]containerPortModel, 0, len(c.Ports))
	for _, p := range c.Ports {
		portModels = append(portModels, containerPortModel{types.StringValue(p.Protocol), types.StringValue(p.HostIP), types.Int64Value(int64(p.HostPort)), types.Int64Value(int64(p.ContainerPort))})
	}
	m.Ports, d = types.ListValueFrom(ctx, types.ObjectType{AttrTypes: containerPortAttrTypes}, portModels)
	diags.Append(d...)
	mountModels := make([]containerMountModel, 0, len(c.Mounts))
	for _, item := range c.Mounts {
		mountModels = append(mountModels, containerMountModel{types.StringValue(item.Type), types.StringValue(item.Source), types.StringValue(item.Target), types.BoolValue(item.ReadOnly), types.StringValue(item.GUID), types.StringValue(item.Owner), types.StringValue(item.Mode)})
	}
	m.Mounts, d = types.ListValueFrom(ctx, types.ObjectType{AttrTypes: containerMountAttrTypes}, mountModels)
	diags.Append(d...)
	m.Restart = types.StringValue(c.Restart)
	m.RestartRetries = types.Int64Value(int64(c.RestartRetries))
	m.StopTimeout = types.Int64Value(int64(c.StopTimeout))
	m.Annotations, d = types.MapValueFrom(ctx, types.StringType, nonNilMap(c.Annotations))
	diags.Append(d...)
	m.ExtraHosts, d = types.ListValueFrom(ctx, types.StringType, nonNil(c.ExtraHosts))
	diags.Append(d...)
	m.ShmSize = types.StringValue(c.ShmSize)
	m.Cores = types.Int64Value(int64(c.Cores))
	m.Memory = types.Int64Value(int64(c.Memory))
	m.StartAtBoot = types.BoolValue(c.StartAtBoot)
	m.StartOrder = types.Int64Value(int64(c.StartOrder))
	m.WebPort = types.Int64Value(int64(c.WebPort))
	m.WebHTTPS = types.BoolValue(c.WebHTTPS)
	m.CatalogApp = types.StringValue(c.CatalogApp)
	m.Stack = types.StringValue(c.Stack)
	m.StackTitle = types.StringValue(c.StackTitle)
	m.Service = types.StringValue(c.Service)
	m.Identity = types.StringValue(c.identity())
	m.RuntimeID = types.StringValue(c.RuntimeID)
	m.RuntimeState = types.StringValue("")
	if c.Runtime != nil {
		m.RuntimeState = types.StringValue(c.Runtime.State)
	}
	m.CPUUsage = types.Float64Value(c.CPUUsage)
	m.MemoryUsage = types.Float64Value(c.MemoryUsage)
	m.UpdateDigest = types.StringValue(c.UpdateDigest)
	m.CreationPending = types.BoolValue(c.CreationPending)
	m.CreatedAt = types.StringValue(c.CreatedAt.UTC().Format(time.RFC3339Nano))
	m.UpdatedAt = types.StringValue(c.UpdatedAt.UTC().Format(time.RFC3339Nano))
	return diags
}

func (r *containerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m containerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	detail, err := r.get(ctx, m)
	if containerMissing(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read Sylve container", err.Error())
		return
	}
	resp.Diagnostics.Append(m.readContainer(ctx, detail)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *containerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, old containerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := m.validate(ctx); err != nil {
		resp.Diagnostics.AddError("Invalid Sylve container configuration", err.Error())
		return
	}
	current, err := r.get(ctx, old)
	if err != nil {
		resp.Diagnostics.AddError("Could not check Sylve container before update", err.Error())
		return
	}
	desired, diags := specFromModel(ctx, m)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !reflect.DeepEqual(currentSpec(current), desired) {
		if err := r.startTask(ctx, http.MethodPut, m.apiPath(), "update", desired, m.OCID.ValueInt64()); err != nil {
			resp.Diagnostics.AddError("Could not update Sylve container specification", err.Error())
			return
		}
	}
	options := map[string]any{}
	if current.Title != m.Title.ValueString() {
		options["title"] = m.Title.ValueString()
	}
	if current.Description != m.Description.ValueString() {
		options["description"] = m.Description.ValueString()
	}
	if current.Cores != uint(m.Cores.ValueInt64()) {
		options["cores"] = m.Cores.ValueInt64()
	}
	if current.Memory != uint64(m.Memory.ValueInt64()) {
		options["memory"] = m.Memory.ValueInt64()
	}
	if current.StartAtBoot != m.StartAtBoot.ValueBool() {
		options["startAtBoot"] = m.StartAtBoot.ValueBool()
	}
	if current.StartOrder != int(m.StartOrder.ValueInt64()) {
		options["startOrder"] = m.StartOrder.ValueInt64()
	}
	if len(options) > 0 {
		if err := r.client.call(ctx, http.MethodPatch, m.apiPath()+"/options", options, nil); err != nil {
			resp.Diagnostics.AddError("Could not update Sylve container options", err.Error())
			return
		}
	}
	current, err = r.get(ctx, old)
	if err != nil {
		resp.Diagnostics.AddError("Could not read updated Sylve container", err.Error())
		return
	}
	resp.Diagnostics.Append(m.readContainer(ctx, current)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *containerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m containerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.get(ctx, m); containerMissing(err) {
		return
	} else if err != nil {
		resp.Diagnostics.AddError("Could not verify Sylve container before deletion", err.Error())
		return
	}
	endpoint := m.apiPath() + "?deleteVolumes=" + strconv.FormatBool(m.DeleteVolumes.ValueBool())
	if err := r.startTask(ctx, http.MethodDelete, endpoint, "delete", nil, m.OCID.ValueInt64()); containerMissing(err) {
		return
	} else if err != nil {
		resp.Diagnostics.AddError("Could not delete Sylve container", err.Error())
	}
}

func (r *containerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	ocid, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil || ocid < 1 || ocid > 9999 {
		resp.Diagnostics.AddError("Invalid container import ID", "Use the numeric Sylve OCID from 1 to 9999.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("oc_id"), ocid)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("start_after_create"), false)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("delete_volumes_on_destroy"), false)...)
}

type containerDataModel struct {
	OCID            types.Int64  `tfsdk:"oc_id"`
	Name            types.String `tfsdk:"name"`
	Title           types.String `tfsdk:"title"`
	Description     types.String `tfsdk:"description"`
	Pool            types.String `tfsdk:"pool"`
	Image           types.String `tfsdk:"image"`
	OS              types.String `tfsdk:"os"`
	State           types.String `tfsdk:"state"`
	UpdateAvailable types.Bool   `tfsdk:"update_available"`
	DataJSON        types.String `tfsdk:"data_json"`
}

func (*containerDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_container"
}
func (*containerDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = datasourceschema.Schema{Description: "Reads one Sylve container by OCID.", Attributes: map[string]datasourceschema.Attribute{"oc_id": datasourceschema.Int64Attribute{Required: true}, "name": datasourceschema.StringAttribute{Computed: true}, "title": datasourceschema.StringAttribute{Computed: true}, "description": datasourceschema.StringAttribute{Computed: true}, "pool": datasourceschema.StringAttribute{Computed: true}, "image": datasourceschema.StringAttribute{Computed: true}, "os": datasourceschema.StringAttribute{Computed: true}, "state": datasourceschema.StringAttribute{Computed: true}, "update_available": datasourceschema.BoolAttribute{Computed: true}, "data_json": datasourceschema.StringAttribute{Computed: true, Sensitive: true}}}
}
func (d *containerDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*sylveClient)
	if !ok {
		resp.Diagnostics.AddError("Invalid Sylve client", fmt.Sprintf("Unexpected client type %T", req.ProviderData))
		return
	}
	d.client = client
}
func (d *containerDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var state containerDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if state.OCID.ValueInt64() < 1 || state.OCID.ValueInt64() > 9999 {
		resp.Diagnostics.AddError("Invalid container OCID", "oc_id must be from 1 to 9999")
		return
	}
	var detail containerDetail
	raw, err := readJSONEndpoint(ctx, d.client, "/container/"+strconv.FormatInt(state.OCID.ValueInt64(), 10))
	if err != nil {
		resp.Diagnostics.AddError("Could not read Sylve container", err.Error())
		return
	}
	if err := json.Unmarshal([]byte(raw.ValueString()), &detail); err != nil {
		resp.Diagnostics.AddError("Could not decode Sylve container", err.Error())
		return
	}
	state.Name = types.StringValue(detail.Name)
	state.Title = types.StringValue(detail.Title)
	state.Description = types.StringValue(detail.Description)
	state.Pool = types.StringValue(detail.Pool)
	state.Image = types.StringValue(detail.Image)
	state.OS = types.StringValue(detail.OS)
	state.State = types.StringValue("")
	if detail.Runtime != nil {
		state.State = types.StringValue(detail.Runtime.State)
	}
	state.UpdateAvailable = types.BoolValue(detail.UpdateDigest != "")
	state.DataJSON = raw
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
