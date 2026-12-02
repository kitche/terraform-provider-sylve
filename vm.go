package main

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_      resource.ResourceWithImportState = (*vmResource)(nil)
	_      resource.ResourceWithConfigure   = (*vmResource)(nil)
	vmName                                  = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
)

type vmResource struct{ client *sylveClient }

type vmModel struct {
	RID             types.Int64  `tfsdk:"rid"`
	DiskPool        types.String `tfsdk:"disk_pool"`
	DiskSize        types.Int64  `tfsdk:"disk_size_bytes"`
	DiskType        types.String `tfsdk:"disk_type"`
	ISO             types.String `tfsdk:"iso_id"`
	Switch          types.String `tfsdk:"switch_name"`
	IPv4            types.String `tfsdk:"ipv4_cidr"`
	Gateway         types.String `tfsdk:"ipv4_gateway"`
	UserData        types.String `tfsdk:"cloud_init_user_data"`
	Memory          types.Int64  `tfsdk:"memory_bytes"`
	Cores           types.Int64  `tfsdk:"cores"`
	TemplateID      types.Int64  `tfsdk:"template_id"`
	Name            types.String `tfsdk:"name"`
	RewriteIdentity types.Bool   `tfsdk:"rewrite_cloud_init_identity"`
	DeleteVolumes   types.Bool   `tfsdk:"delete_volumes_on_destroy"`
	DeleteRawDisks  types.Bool   `tfsdk:"delete_raw_disks_on_destroy"`
	Identity        types.String `tfsdk:"identity"`
	RAM             types.Int64  `tfsdk:"ram_bytes"`
	CPUSockets      types.Int64  `tfsdk:"cpu_sockets"`
	CPUCores        types.Int64  `tfsdk:"cpu_cores"`
	CPUThreads      types.Int64  `tfsdk:"cpu_threads"`
}

type sylveVM struct {
	RID           int64     `json:"rid"`
	ID            int64     `json:"id"`
	Name          string    `json:"name"`
	CreatedAt     time.Time `json:"createdAt"`
	CloudData     string    `json:"cloudInitData"`
	CloudMetadata string    `json:"cloudInitMetaData"`
	CloudNetwork  string    `json:"cloudInitNetworkConfig"`
	Networks      []struct {
		MAC       string `json:"mac"`
		MACObject *struct {
			Entries []struct {
				Value string `json:"value"`
			} `json:"entries"`
		} `json:"macObj"`
	} `json:"networks"`
	RAM        int64 `json:"ram"`
	CPUSockets int64 `json:"cpuSockets"`
	CPUCores   int64 `json:"cpuCores"`
	CPUThreads int64 `json:"cpuThreads"`
}

func (*vmResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vm"
}

func (*vmResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Creates or clones a Sylve VM and manages its lifecycle.",
		Attributes: map[string]schema.Attribute{
			"disk_pool":                   replaceString("ZFS pool for a new VM disk."),
			"disk_size_bytes":             replaceInt("New boot disk size for a fresh VM, or additional data disk size for a clone."),
			"disk_type":                   replaceString("zvol or raw. Defaults to zvol."),
			"iso_id":                      replaceString("Sylve download UUID of the installer ISO for a fresh VM."),
			"switch_name":                 replaceString("Sylve switch for a fresh VM. Clones inherit their NICs."),
			"ipv4_cidr":                   replaceString("Static IPv4 address and prefix configured by cloud-init."),
			"ipv4_gateway":                replaceString("Optional IPv4 default gateway."),
			"cloud_init_user_data":        sensitiveReplaceString("Optional cloud-init user-data. Clones otherwise retain template user-data."),
			"memory_bytes":                replaceInt("Fresh VM RAM. Defaults to 2 GiB."),
			"cores":                       replaceInt("Fresh VM CPU cores. Defaults to 2."),
			"rid":                         schema.Int64Attribute{Required: true, Description: "Unique Sylve VM resource ID.", PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
			"template_id":                 schema.Int64Attribute{Optional: true, Description: "Source template ID. Omit to create a fresh VM or import an existing VM.", PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
			"name":                        schema.StringAttribute{Required: true, Description: "VM name. Can be changed in place."},
			"rewrite_cloud_init_identity": schema.BoolAttribute{Optional: true, Description: "Rewrite the cloned cloud-init identity. Defaults to true at creation.", PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()}},
			"delete_volumes_on_destroy":   schema.BoolAttribute{Optional: true, Description: "Request deletion of eligible ZFS VM volumes on destroy or replacement. Defaults to false."},
			"delete_raw_disks_on_destroy": schema.BoolAttribute{Optional: true, Description: "Request deletion of eligible raw-disk datasets on destroy or replacement. Defaults to false."},
			"identity":                    schema.StringAttribute{Computed: true, Description: "Server record identity used to guard mutations against RID reuse."},
			"ram_bytes":                   schema.Int64Attribute{Computed: true},
			"cpu_sockets":                 schema.Int64Attribute{Computed: true},
			"cpu_cores":                   schema.Int64Attribute{Computed: true},
			"cpu_threads":                 schema.Int64Attribute{Computed: true},
		},
	}
}

func (r *vmResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (m vmModel) apiPath() string {
	return "/vm/" + strconv.FormatInt(m.RID.ValueInt64(), 10)
}

func (v sylveVM) identity() string {
	return strconv.FormatInt(v.ID, 10) + "/" + v.CreatedAt.UTC().Format(time.RFC3339Nano)
}

func (m *vmModel) readVM(v sylveVM) {
	m.Name = types.StringValue(v.Name)
	m.Identity = types.StringValue(v.identity())
	m.RAM = types.Int64Value(v.RAM)
	m.CPUSockets = types.Int64Value(v.CPUSockets)
	m.CPUCores = types.Int64Value(v.CPUCores)
	m.CPUThreads = types.Int64Value(v.CPUThreads)
}

func (r *vmResource) get(ctx context.Context, m vmModel) (sylveVM, error) {
	var vm sylveVM
	if err := r.client.call(ctx, http.MethodGet, m.apiPath(), nil, &vm); err != nil {
		return vm, err
	}
	if vm.RID != m.RID.ValueInt64() || vm.ID <= 0 || vm.CreatedAt.IsZero() || vm.Name == "" {
		return vm, fmt.Errorf("invalid VM identity in response for RID %d", m.RID.ValueInt64())
	}
	if !m.Identity.IsNull() && !m.Identity.IsUnknown() && m.Identity.ValueString() != vm.identity() {
		return vm, fmt.Errorf("RID %d points to a different Sylve record. Verify the endpoint and state before proceeding", vm.RID)
	}
	return vm, nil
}

func (r *vmResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m vmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rid, templateID, name := m.RID.ValueInt64(), m.TemplateID.ValueInt64(), m.Name.ValueString()
	if rid <= 0 || rid > 9999 || (!m.TemplateID.IsNull() && templateID <= 0) || !vmName.MatchString(name) {
		resp.Diagnostics.AddError("Invalid VM configuration", "Use a RID from 1 to 9999, a positive template ID when supplied, and a name with letters, digits, underscores, or hyphens.")
		return
	}
	if _, err := r.get(ctx, m); !vmMissing(err) {
		if err != nil {
			resp.Diagnostics.AddError("Could not check Sylve RID", err.Error())
		} else {
			resp.Diagnostics.AddError("Sylve RID already exists", fmt.Sprintf("RID %d is occupied. Choose a free RID or import the existing VM explicitly.", rid))
		}
		return
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if err := m.validateProvisioning(); err != nil {
		resp.Diagnostics.AddError("Invalid VM configuration", err.Error())
		return
	}
	if err := r.provision(ctx, m); err != nil {
		resp.Diagnostics.AddError("Could not provision Sylve VM", fmt.Sprintf("%s. Check Sylve tasks and RID %d before retrying.", err, rid))
		return
	}
	vm, err := r.get(ctx, m)
	if err != nil {
		resp.Diagnostics.AddError("Could not read provisioned VM", err.Error())
		return
	}
	if vm.Name != name {
		resp.Diagnostics.AddError("Unexpected VM name", fmt.Sprintf("RID %d has name %q.", rid, vm.Name))
		return
	}
	m.readVM(vm)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if !resp.Diagnostics.HasError() {
		if err := r.configureGuest(ctx, m, vm); err != nil {
			resp.Diagnostics.AddError("Could not finish VM configuration", err.Error())
		}
	}
}

func (r *vmResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m vmModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vm, err := r.get(ctx, m)
	if vmMissing(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read Sylve VM", err.Error())
		return
	}
	m.readVM(vm)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *vmResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, old vmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := m.Name.ValueString()
	if !vmName.MatchString(name) {
		resp.Diagnostics.AddError("Invalid VM name", "Use only letters, digits, underscores, and hyphens.")
		return
	}
	vm, err := r.get(ctx, old)
	if err != nil {
		resp.Diagnostics.AddError("Could not check Sylve VM before update", err.Error())
		return
	}
	if vm.Name != name {
		input := map[string]string{"name": name}
		if err := r.client.call(ctx, http.MethodPatch, m.apiPath()+"/name", input, nil); err != nil {
			resp.Diagnostics.AddError("Could not rename Sylve VM", err.Error())
			return
		}
		vm, err = r.get(ctx, old)
		if err != nil {
			resp.Diagnostics.AddError("Could not read renamed Sylve VM", err.Error())
			return
		}
		if vm.Name != name {
			resp.Diagnostics.AddError("Sylve VM rename did not take effect", fmt.Sprintf("Expected %q, got %q.", name, vm.Name))
			return
		}
	}
	m.readVM(vm)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *vmResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m vmModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.get(ctx, m); err != nil {
		if !vmMissing(err) {
			resp.Diagnostics.AddError("Could not check Sylve VM before deletion", err.Error())
		}
		return
	}
	endpoint := fmt.Sprintf("%s?deletemacs=false&deleterawdisks=%t&deletevolumes=%t", m.apiPath(), m.DeleteRawDisks.ValueBool(), m.DeleteVolumes.ValueBool())
	var result struct {
		Warnings         []string `json:"warnings"`
		RetainedDatasets []string `json:"retainedDatasets"`
	}
	if err := r.client.call(ctx, http.MethodDelete, endpoint, nil, &result); err != nil {
		if !vmMissing(err) {
			resp.Diagnostics.AddError("Could not delete Sylve VM", err.Error())
		}
		return
	}
	if len(result.Warnings) > 0 {
		resp.Diagnostics.AddWarning("Sylve VM removal warnings", strings.Join(result.Warnings, "\n"))
	}
	if len(result.RetainedDatasets) > 0 {
		resp.Diagnostics.AddWarning("Sylve retained VM datasets", strings.Join(result.RetainedDatasets, "\n"))
	}
}

func (*vmResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	rid, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil || rid <= 0 {
		resp.Diagnostics.AddError("Invalid Sylve import ID", "Use a positive numeric Sylve VM RID.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("rid"), rid)...)
}
