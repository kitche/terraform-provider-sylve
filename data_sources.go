package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSourceWithConfigure = (*nodeDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*apiDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*jsonEndpointDataSource)(nil)
)

type dataSourceClient struct{ client *sylveClient }

func (d *dataSourceClient) configure(req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

type nodeDataSource struct{ dataSourceClient }

type nodeDataSourceModel struct {
	Hostname        types.String `tfsdk:"hostname"`
	SylveVersion    types.String `tfsdk:"sylve_version"`
	SylveCommit     types.String `tfsdk:"sylve_commit"`
	ClusterProtocol types.Int64  `tfsdk:"cluster_protocol"`
	LogicalCores    types.Int64  `tfsdk:"logical_cores"`
	RAMTotal        types.Int64  `tfsdk:"ram_total_bytes"`
	DiskTotal       types.Int64  `tfsdk:"disk_total_bytes"`
	GuestIDs        types.List   `tfsdk:"guest_ids"`
}

type sylveNodeInfo struct {
	Hostname        string  `json:"hostname"`
	SylveVersion    string  `json:"sylveVersion"`
	SylveCommit     string  `json:"sylveCommit"`
	ClusterProtocol int64   `json:"clusterProtocol"`
	LogicalCores    int64   `json:"logicalCores"`
	RAMTotal        int64   `json:"ramTotal"`
	DiskTotal       int64   `json:"diskTotal"`
	GuestIDs        []int64 `json:"guestIds"`
}

func (*nodeDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_node"
}

func (*nodeDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads stable identity and capacity information for the connected Sylve node.",
		Attributes: map[string]schema.Attribute{
			"hostname":         schema.StringAttribute{Computed: true},
			"sylve_version":    schema.StringAttribute{Computed: true},
			"sylve_commit":     schema.StringAttribute{Computed: true},
			"cluster_protocol": schema.Int64Attribute{Computed: true},
			"logical_cores":    schema.Int64Attribute{Computed: true},
			"ram_total_bytes":  schema.Int64Attribute{Computed: true},
			"disk_total_bytes": schema.Int64Attribute{Computed: true},
			"guest_ids":        schema.ListAttribute{Computed: true, ElementType: types.Int64Type},
		},
	}
}

func (d *nodeDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.configure(req, resp)
}

func (d *nodeDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	var info sylveNodeInfo
	if err := d.client.call(ctx, http.MethodGet, "/info/node", nil, &info); err != nil {
		resp.Diagnostics.AddError("Could not read Sylve node", err.Error())
		return
	}
	guestIDs, diagnostics := types.ListValueFrom(ctx, types.Int64Type, info.GuestIDs)
	resp.Diagnostics.Append(diagnostics...)
	if resp.Diagnostics.HasError() {
		return
	}
	state := nodeDataSourceModel{
		Hostname:        types.StringValue(info.Hostname),
		SylveVersion:    types.StringValue(info.SylveVersion),
		SylveCommit:     types.StringValue(info.SylveCommit),
		ClusterProtocol: types.Int64Value(info.ClusterProtocol),
		LogicalCores:    types.Int64Value(info.LogicalCores),
		RAMTotal:        types.Int64Value(info.RAMTotal),
		DiskTotal:       types.Int64Value(info.DiskTotal),
		GuestIDs:        guestIDs,
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

type apiDataSource struct{ dataSourceClient }

type apiDataSourceModel struct {
	Path     types.String `tfsdk:"path"`
	DataJSON types.String `tfsdk:"data_json"`
}

func (*apiDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api"
}

func (*apiDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Performs an authenticated GET against a Sylve API path. This read-only escape hatch exposes current endpoints not yet represented by a typed data source.",
		Attributes: map[string]schema.Attribute{
			"path":      schema.StringAttribute{Required: true, Description: "API-relative path beginning with /, for example /network/switch. Query parameters are allowed."},
			"data_json": schema.StringAttribute{Computed: true, Sensitive: true, Description: "Canonical JSON from the response data envelope. It is sensitive because arbitrary API responses can contain private configuration."},
		},
	}
}

func (d *apiDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.configure(req, resp)
}

func validAPIPath(value string) bool {
	if !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || strings.ContainsAny(value, "\\#") {
		return false
	}
	u, err := url.ParseRequestURI(value)
	if err != nil || u.IsAbs() || u.Host != "" || u.Fragment != "" {
		return false
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == ".." || part == "." {
			return false
		}
	}
	path := strings.ToLower(strings.TrimRight(u.Path, "/"))
	if strings.HasPrefix(path, "/auth/") || strings.HasPrefix(path, "/vnc/") ||
		strings.Contains(path, "/terminal") || strings.Contains(path, "/console") ||
		strings.Contains(path, "/stream") || strings.Contains(path, "/ticket") ||
		strings.HasSuffix(path, "/download") || strings.HasSuffix(path, "/archive") ||
		strings.HasSuffix(path, "/logs") || strings.HasSuffix(path, "/logs/live") ||
		strings.HasSuffix(path, "/icon") {
		return false
	}
	return true
}

func readJSONEndpoint(ctx context.Context, client *sylveClient, path string) (types.String, error) {
	var raw json.RawMessage
	if err := client.call(ctx, http.MethodGet, path, nil, &raw); err != nil {
		return types.StringNull(), err
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return types.StringNull(), fmt.Errorf("canonicalize Sylve response: %w", err)
	}
	return types.StringValue(compact.String()), nil
}

func (d *apiDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var state apiDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	path := state.Path.ValueString()
	if !validAPIPath(path) {
		resp.Diagnostics.AddError("Invalid Sylve API path", "path must be a JSON GET endpoint expressed as an API-relative path beginning with one slash. Hosts, fragments, backslashes, dot segments, authentication, consoles, terminals, streams, live logs, archives, and binary downloads are not allowed")
		return
	}
	data, err := readJSONEndpoint(ctx, d.client, path)
	if err != nil {
		resp.Diagnostics.AddError("Could not read Sylve API path", err.Error())
		return
	}
	state.DataJSON = data
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

type endpointDataSourceSpec struct {
	Name, Path, Description string
}

type jsonEndpointDataSource struct {
	dataSourceClient
	spec endpointDataSourceSpec
}

type jsonEndpointModel struct {
	DataJSON types.String `tfsdk:"data_json"`
}

func (d *jsonEndpointDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.spec.Name
}

func (d *jsonEndpointDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: d.spec.Description,
		Attributes: map[string]schema.Attribute{
			"data_json": schema.StringAttribute{Computed: true, Sensitive: true, Description: "Canonical JSON from the Sylve response data envelope."},
		},
	}
}

func (d *jsonEndpointDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.configure(req, resp)
}

func (d *jsonEndpointDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	data, err := readJSONEndpoint(ctx, d.client, d.spec.Path)
	if err != nil {
		resp.Diagnostics.AddError("Could not read Sylve "+d.spec.Name, err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &jsonEndpointModel{DataJSON: data})...)
}

var endpointDataSources = []endpointDataSourceSpec{
	{"vms", "/vm", "Reads all virtual machines, including hardware, storage, and network state."},
	{"vm_templates", "/vm/templates", "Reads VM templates."},
	{"jails", "/jail", "Reads all jails, including options, storage, and network state."},
	{"jail_templates", "/jail/templates", "Reads jail templates."},

	{"containers", "/container", "Reads Podman containers managed by Sylve."},
	{"container_ports", "/container/ports", "Reads host ports currently used by containers and other services."},
	{"container_networks", "/container/networks", "Reads container networks."},
	{"container_catalog", "/container/catalog", "Reads the available container application catalog."},
	{"container_registry_credentials", "/container/registry-credentials", "Reads container registry credential metadata; passwords are omitted by Sylve."},
	{"cluster", "/cluster", "Reads cluster configuration and state."},
	{"cluster_nodes", "/cluster/nodes", "Reads cluster nodes."},
	{"backup_jobs", "/cluster/backups/jobs", "Reads cluster backup jobs."},
	{"backup_targets", "/cluster/backups/targets", "Reads cluster backup targets."},
	{"replication_policies", "/cluster/replication/policies", "Reads cluster replication policies."},
	{"certificates", "/certificates", "Reads TLS certificate metadata."},
	{"disks", "/disk", "Reads host disks."},
	{"smart_schedules", "/disk/smart/self-test/schedules", "Reads SMART self-test schedules."},
	{"dynamic_dns_entries", "/dynamic-dns/entries", "Reads dynamic DNS entries."},
	{"iscsi_initiators", "/iscsi/initiators", "Reads iSCSI initiators."},
	{"iscsi_targets", "/iscsi/targets", "Reads iSCSI targets."},
	{"mdns_records", "/mdns/records", "Reads mDNS records."},
	{"network_interfaces", "/network/interface", "Reads network interfaces."},
	{"network_objects", "/network/object", "Reads named network objects."},
	{"network_switches", "/network/switch", "Reads standard and manual network switches."},
	{"static_routes", "/network/route", "Reads static routes."},
	{"dhcp_ranges", "/network/dhcp/range", "Reads DHCP ranges."},
	{"dhcp_leases", "/network/dhcp/lease", "Reads DHCP leases."},
	{"firewall_traffic_rules", "/network/firewall/traffic", "Reads ordered firewall traffic rules."},
	{"firewall_nat_rules", "/network/firewall/nat", "Reads ordered firewall NAT rules."},
	{"wireguard_clients", "/network/wireguard/clients", "Reads WireGuard clients when the service is available."},
	{"nfs_shares", "/nfs/shares", "Reads NFS shares."},
	{"samba_shares", "/samba/shares", "Reads Samba shares."},
	{"notifications", "/notifications", "Reads notifications."},
	{"notification_rules", "/notifications/rules", "Reads notification rules."},
	{"system_settings", "/system/basic-settings", "Reads basic host settings."},
	{"pci_devices", "/system/pci-devices", "Reads PCI devices."},
	{"ppt_devices", "/system/ppt-devices", "Reads managed PCI passthrough devices."},
	{"cloud_init_templates", "/utilities/cloud-init/templates", "Reads cloud-init templates."},
	{"downloads", "/utilities/downloads", "Reads downloader and upload records."},
	{"zfs_pools", "/zfs/pools", "Reads ZFS pools."},
	{"zfs_datasets", "/zfs/datasets", "Reads ZFS filesystems and volumes."},
	{"zfs_snapshots", "/zfs/snapshots", "Reads ZFS snapshots."},
	{"zfs_periodic_snapshot_jobs", "/zfs/datasets/snapshot/periodic", "Reads periodic ZFS snapshot jobs."},
	{"zfs_scrub_schedules", "/zfs/pools/scrub/schedules", "Reads ZFS scrub schedules."},
}

func sylveDataSources() []func() datasource.DataSource {
	factories := []func() datasource.DataSource{
		func() datasource.DataSource { return &nodeDataSource{} },
		func() datasource.DataSource { return &apiDataSource{} },
	}
	for _, spec := range endpointDataSources {
		spec := spec
		factories = append(factories, func() datasource.DataSource { return &jsonEndpointDataSource{spec: spec} })
	}
	return factories
}
