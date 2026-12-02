package main

import (
	"context"
	"fmt"
	"net/http"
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

type jailResource struct{ client *sylveClient }
type jailModel struct {
	CTID       types.Int64  `tfsdk:"ctid"`
	Name       types.String `tfsdk:"name"`
	Template   types.Int64  `tfsdk:"template_id"`
	Pool       types.String `tfsdk:"pool"`
	Base       types.String `tfsdk:"base"`
	Bootstrap  types.String `tfsdk:"bootstrap_name"`
	Switch     types.String `tfsdk:"switch_name"`
	IPv4       types.String `tfsdk:"ipv4_cidr"`
	Gateway    types.String `tfsdk:"ipv4_gateway"`
	DHCP       types.Bool   `tfsdk:"dhcp"`
	Quota      types.Int64  `tfsdk:"root_quota_bytes"`
	DeleteRoot types.Bool   `tfsdk:"delete_root_on_destroy"`
	Identity   types.String `tfsdk:"identity"`
	RootGUID   types.String `tfsdk:"root_dataset_guid"`
}

type sylveJail struct {
	ID        int64     `json:"id"`
	CTID      int64     `json:"ctId"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	Networks  []struct {
		ID             int64  `json:"id"`
		SLAAC          bool   `json:"slaac"`
		IPv6Gateway    *int64 `json:"ipv6GwId"`
		DefaultGateway bool   `json:"defaultGateway"`
	} `json:"networks"`
	Storages []struct {
		GUID   string `json:"guid"`
		IsBase bool   `json:"isBase"`
	} `json:"storages"`
}

func (*jailResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_jail"
}

func (*jailResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Creates or clones a Sylve jail with a ZFS root dataset.",
		Attributes: map[string]schema.Attribute{
			"ctid":                   schema.Int64Attribute{Required: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
			"name":                   schema.StringAttribute{Required: true},
			"template_id":            replaceInt("Source jail template ID. Omit for a fresh jail."),
			"pool":                   replaceString("ZFS pool for the jail root. Required for fresh jails. Clones can inherit the template pool."),
			"base":                   replaceString("Sylve download UUID of a FreeBSD jail base."),
			"bootstrap_name":         replaceString("Fresh jail bootstrap name. Supply this or base."),
			"switch_name":            replaceString("Sylve switch name. Clones can inherit their NIC and switch."),
			"ipv4_cidr":              replaceString("Static IPv4 address and prefix."),
			"ipv4_gateway":           replaceString("Optional IPv4 default gateway."),
			"dhcp":                   schema.BoolAttribute{Optional: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()}},
			"root_quota_bytes":       replaceInt("Optional ZFS quota for the root dataset."),
			"delete_root_on_destroy": schema.BoolAttribute{Optional: true, Description: "Delete the root dataset during destroy or replacement. Defaults to false."},
			"identity":               schema.StringAttribute{Computed: true},
			"root_dataset_guid":      schema.StringAttribute{Computed: true},
		},
	}
}

func (r *jailResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (m jailModel) apiPath() string {
	return fmt.Sprintf("/jail/%d", m.CTID.ValueInt64())
}

func (j sylveJail) identity() string {
	return fmt.Sprintf("%d/%s", j.ID, j.CreatedAt.UTC().Format(time.RFC3339Nano))
}

func (j sylveJail) rootGUID() string {
	for _, storage := range j.Storages {
		if storage.IsBase {
			return storage.GUID
		}
	}
	return ""
}

func (m *jailModel) readJail(j sylveJail) {
	m.Identity = types.StringValue(j.identity())
	m.Name = types.StringValue(j.Name)
	m.RootGUID = types.StringValue(j.rootGUID())
}

func (r *jailResource) get(ctx context.Context, m jailModel) (sylveJail, error) {
	var jail sylveJail
	if err := r.client.call(ctx, http.MethodGet, m.apiPath(), nil, &jail); err != nil {
		return jail, err
	}
	if jail.CTID != m.CTID.ValueInt64() || jail.ID <= 0 || jail.CreatedAt.IsZero() || jail.Name == "" {
		return jail, fmt.Errorf("invalid jail identity for CTID %d", m.CTID.ValueInt64())
	}
	if !m.Identity.IsNull() && !m.Identity.IsUnknown() && m.Identity.ValueString() != jail.identity() {
		return jail, fmt.Errorf("CTID %d points to a different Sylve record", jail.CTID)
	}
	return jail, nil
}

func (m jailModel) validate() error {
	if m.CTID.ValueInt64() <= 0 || m.CTID.ValueInt64() > 9999 || !vmName.MatchString(m.Name.ValueString()) {
		return fmt.Errorf("use a CTID from 1 to 9999 and a name containing letters, digits, underscores, or hyphens")
	}
	if err := validateIPv4(m.IPv4.ValueString(), m.Gateway.ValueString()); err != nil {
		return err
	}
	if m.DHCP.ValueBool() && m.IPv4.ValueString() != "" {
		return fmt.Errorf("choose DHCP or a static IPv4 address")
	}
	if !m.Quota.IsNull() && m.Quota.ValueInt64() <= 0 {
		return fmt.Errorf("root_quota_bytes must be positive")
	}
	base, bootstrap := m.Base.ValueString(), m.Bootstrap.ValueString()
	if m.Template.IsNull() {
		if m.Pool.ValueString() == "" || (base == "") == (bootstrap == "") {
			return fmt.Errorf("fresh jails require pool and exactly one of base or bootstrap_name")
		}
		if (m.DHCP.ValueBool() || m.IPv4.ValueString() != "") && (m.Switch.ValueString() == "" || strings.EqualFold(m.Switch.ValueString(), "none") || strings.EqualFold(m.Switch.ValueString(), "inherit")) {
			return fmt.Errorf("fresh jails with DHCP or static IPv4 require an attached switch")
		}
	} else if m.Template.ValueInt64() <= 0 || base != "" || bootstrap != "" {
		return fmt.Errorf("clones require a positive template_id and inherit their base")
	}
	return nil
}

func (r *jailResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m jailModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := m.validate(); err != nil {
		resp.Diagnostics.AddError("Invalid Sylve jail configuration", err.Error())
		return
	}
	if _, err := r.get(ctx, m); !guestMissing(err, "jail") {
		detail := "Choose a free CTID or import the existing jail."
		if err != nil {
			detail = err.Error()
		}
		resp.Diagnostics.AddError("Could not reserve Sylve CTID", detail)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	ctid, name := m.CTID.ValueInt64(), m.Name.ValueString()
	var err error
	if m.Template.IsNull() {
		switchName := m.Switch.ValueString()
		if switchName == "" {
			switchName = "none"
		}
		err = r.client.startCreationTask(ctx, "/jail?async=true", map[string]any{
			"ctId": ctid, "name": name, "pool": m.Pool.ValueString(), "type": "freebsd",
			"base": m.Base.ValueString(), "bootstrapName": m.Bootstrap.ValueString(),
			"switchName": switchName, "dhcp": m.DHCP.ValueBool(), "resourceLimits": false,
			"ipv4Raw": m.IPv4.ValueString(), "ipv4GwRaw": m.Gateway.ValueString(),
		}, "jail", ctid)
	} else {
		template := m.Template.ValueInt64()
		err = r.client.startCreationTask(ctx, fmt.Sprintf("/jail/templates/%d/jails", template), map[string]any{
			"mode": "single", "ctid": ctid, "name": name, "pool": m.Pool.ValueString(),
		}, "jail-template", template)
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not provision Sylve jail", fmt.Sprintf("%s. Check Sylve tasks and CTID %d before retrying.", err, ctid))
		return
	}
	j, err := r.get(ctx, m)
	if err != nil {
		resp.Diagnostics.AddError("Could not read new jail", err.Error())
		return
	}
	if j.Name != name {
		resp.Diagnostics.AddError("Unexpected jail name", fmt.Sprintf("CTID %d has name %q.", ctid, j.Name))
		return
	}
	m.readJail(j)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if !resp.Diagnostics.HasError() {
		if err := r.configureGuest(ctx, m, j); err != nil {
			resp.Diagnostics.AddError("Could not finish jail configuration", err.Error())
		}
	}
}

func (r *jailResource) configureGuest(ctx context.Context, m jailModel, j sylveJail) error {
	if !m.Template.IsNull() && (!m.IPv4.IsNull() || !m.DHCP.IsNull() || !m.Switch.IsNull()) {
		input := map[string]any{}
		if !m.Switch.IsNull() {
			input["switchName"] = m.Switch.ValueString()
		}
		if !m.IPv4.IsNull() || !m.DHCP.IsNull() {
			input["dhcp"] = m.DHCP.ValueBool()
			input["ip4Raw"] = m.IPv4.ValueString()
			input["ip4gwRaw"] = m.Gateway.ValueString()
		}
		endpoint := m.apiPath() + "/networks"
		switch len(j.Networks) {
		case 0:
			if m.Switch.ValueString() == "" {
				return fmt.Errorf("a jail clone without a NIC requires switch_name to configure networking")
			}
			input["name"] = "tofu-lan"
			input["defaultGateway"] = m.DHCP.ValueBool() || m.Gateway.ValueString() != ""
			if err := r.client.call(ctx, http.MethodPost, endpoint, input, nil); err != nil {
				return err
			}
		case 1:
			if !m.IPv4.IsNull() || !m.DHCP.IsNull() {
				nic := j.Networks[0]
				input["defaultGateway"] = m.DHCP.ValueBool() || m.Gateway.ValueString() != "" ||
					(nic.DefaultGateway && (nic.SLAAC || nic.IPv6Gateway != nil))
			}
			if err := r.client.call(ctx, http.MethodPatch, fmt.Sprintf("%s/%d", endpoint, j.Networks[0].ID), input, nil); err != nil {
				return err
			}
		default:
			return fmt.Errorf("a jail clone with multiple NICs requires a template with a single NIC to override networking")
		}
	}
	if !m.Quota.IsNull() {
		guid := j.rootGUID()
		if _, err := strconv.ParseUint(guid, 10, 64); err != nil {
			return fmt.Errorf("Sylve did not return a valid root ZFS dataset GUID")
		}
		return r.client.call(ctx, http.MethodPatch, "/zfs/datasets/filesystem/"+guid, map[string]any{
			"properties": map[string]string{"quota": strconv.FormatInt(m.Quota.ValueInt64(), 10)},
		}, nil)
	}
	return nil
}

func (r *jailResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m jailModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	j, err := r.get(ctx, m)
	if guestMissing(err, "jail") {
		resp.State.RemoveResource(ctx)
	} else if err != nil {
		resp.Diagnostics.AddError("Could not read Sylve jail", err.Error())
	} else {
		m.readJail(j)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

func (r *jailResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, old jailModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !vmName.MatchString(m.Name.ValueString()) {
		resp.Diagnostics.AddError("Invalid jail name", "Use letters, digits, underscores, or hyphens.")
		return
	}
	j, err := r.get(ctx, old)
	if err == nil && j.Name != m.Name.ValueString() {
		err = r.client.call(ctx, http.MethodPatch, m.apiPath()+"/name", map[string]string{"name": m.Name.ValueString()}, nil)
		if err == nil {
			j, err = r.get(ctx, old)
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not update Sylve jail", err.Error())
		return
	}
	if j.Name != m.Name.ValueString() {
		resp.Diagnostics.AddError("Sylve jail rename did not take effect", fmt.Sprintf("Got %q.", j.Name))
		return
	}
	m.readJail(j)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *jailResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m jailModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.get(ctx, m); err != nil {
		if !guestMissing(err, "jail") {
			resp.Diagnostics.AddError("Could not check Sylve jail before deletion", err.Error())
		}
		return
	}
	endpoint := fmt.Sprintf("%s?deletemacs=false&deleterootfs=%t", m.apiPath(), m.DeleteRoot.ValueBool())
	var result struct {
		Warnings []string `json:"warnings"`
		Retained []string `json:"retainedDatasets"`
	}
	if err := r.client.call(ctx, http.MethodDelete, endpoint, nil, &result); err != nil {
		if !guestMissing(err, "jail") {
			resp.Diagnostics.AddError("Could not delete Sylve jail", err.Error())
		}
		return
	}
	if len(result.Warnings) > 0 {
		resp.Diagnostics.AddWarning("Sylve jail removal warnings", strings.Join(result.Warnings, "\n"))
	}
	if len(result.Retained) > 0 {
		resp.Diagnostics.AddWarning("Sylve retained jail datasets", strings.Join(result.Retained, "\n"))
	}
}

func (*jailResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	ctid, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil || ctid <= 0 {
		resp.Diagnostics.AddError("Invalid Sylve import ID", "Use a positive numeric jail CTID.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("ctid"), ctid)...)
}
