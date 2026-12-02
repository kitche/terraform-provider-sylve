package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
)

func replaceString(description string) schema.StringAttribute {
	return schema.StringAttribute{Optional: true, Description: description, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}}
}

func sensitiveReplaceString(description string) schema.StringAttribute {
	attr := replaceString(description)
	attr.Sensitive = true
	return attr
}

func replaceInt(description string) schema.Int64Attribute {
	return schema.Int64Attribute{Optional: true, Description: description, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}}
}

func validateIPv4(cidr, gateway string) error {
	if cidr != "" {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil || !prefix.Addr().Is4() {
			return fmt.Errorf("ipv4_cidr must be an IPv4 address with a prefix length")
		}
	}
	if gateway != "" {
		addr, err := netip.ParseAddr(gateway)
		if cidr == "" || err != nil || !addr.Is4() {
			return fmt.Errorf("ipv4_gateway requires ipv4_cidr and must be an IPv4 address")
		}
	}
	return nil
}

func (c *sylveClient) startCreationTask(ctx context.Context, endpoint string, input map[string]any, guestType string, id int64) error {
	var task struct {
		ID int64 `json:"taskId"`
	}
	if err := c.call(ctx, http.MethodPost, endpoint, input, &task); err != nil {
		return err
	}
	return c.waitTask(ctx, task.ID, guestType, id, "create")
}

func (m vmModel) validateProvisioning() error {
	if err := validateIPv4(m.IPv4.ValueString(), m.Gateway.ValueString()); err != nil {
		return err
	}
	pool, size, kind := m.DiskPool.ValueString(), m.DiskSize.ValueInt64(), m.DiskType.ValueString()
	if (!m.DiskSize.IsNull() || !m.DiskType.IsNull() || !m.DiskPool.IsNull()) &&
		(pool == "" || size < 128<<20 || (kind != "" && kind != "raw" && kind != "zvol")) {
		return fmt.Errorf("a new disk needs disk_pool, disk_size_bytes of at least 128 MiB, and disk_type of raw or zvol if supplied")
	}
	if !m.UserData.IsNull() && strings.TrimSpace(m.UserData.ValueString()) == "" {
		return fmt.Errorf("cloud_init_user_data must contain cloud-init configuration")
	}
	if !m.TemplateID.IsNull() {
		if !m.Memory.IsNull() || !m.Cores.IsNull() || !m.ISO.IsNull() || !m.Switch.IsNull() {
			return fmt.Errorf("clones inherit their CPU, RAM, installer media and NICs; omit memory_bytes, cores, iso_id and switch_name")
		}
	} else {
		if (!m.Memory.IsNull() && m.Memory.ValueInt64() <= 0) || (!m.Cores.IsNull() && m.Cores.ValueInt64() <= 0) {
			return fmt.Errorf("memory_bytes and cores must be positive")
		}
		if m.IPv4.ValueString() != "" && (m.Switch.ValueString() == "" || strings.EqualFold(m.Switch.ValueString(), "none")) {
			return fmt.Errorf("a fresh VM with a static IPv4 address requires switch_name")
		}
		if (m.IPv4.ValueString() != "" || !m.UserData.IsNull()) && (m.ISO.ValueString() == "" || m.DiskSize.IsNull()) {
			return fmt.Errorf("fresh VM cloud-init requires iso_id for a Sylve cloud-init image and a new disk")
		}
	}
	return nil
}

func (m vmModel) diskType() string {
	if m.DiskType.ValueString() == "" {
		return "zvol"
	}
	return m.DiskType.ValueString()
}

func (r *vmResource) provision(ctx context.Context, m vmModel) error {
	rid, name := m.RID.ValueInt64(), m.Name.ValueString()
	if !m.TemplateID.IsNull() {
		template := m.TemplateID.ValueInt64()
		return r.client.startCreationTask(ctx, fmt.Sprintf("/vm/templates/%d/vms", template), map[string]any{
			"mode": "single", "rid": rid, "name": name,
			"rewriteCloudInitIdentity": m.RewriteIdentity.IsNull() || m.RewriteIdentity.ValueBool(),
		}, "vm-template", template)
	}
	memory, cores := int64(2<<30), int64(2)
	if !m.Memory.IsNull() {
		memory = m.Memory.ValueInt64()
	}
	if !m.Cores.IsNull() {
		cores = m.Cores.ValueInt64()
	}
	storageType := "none"
	if !m.DiskSize.IsNull() {
		storageType = m.diskType()
	}
	userData := m.UserData.ValueString()
	if userData == "" && m.IPv4.ValueString() != "" {
		userData = "#cloud-config\n{}\n"
	}
	metadata := ""
	if userData != "" {
		metadata = fmt.Sprintf("instance-id: sylve-%d\nlocal-hostname: %s\n", rid, name)
	}
	return r.client.call(ctx, http.MethodPost, "/vm", map[string]any{
		"rid": rid, "name": name, "cpuSockets": 1, "cpuCores": cores, "cpuThreads": 1, "ram": memory,
		"bootRom": "uefi", "serial": true, "iso": m.ISO.ValueString(),
		"storageType": storageType, "storagePool": m.DiskPool.ValueString(),
		"storageSize": m.DiskSize.ValueInt64(), "storageEmulationType": "virtio-blk",
		"switchName": m.Switch.ValueString(), "switchEmulationType": "virtio",
		"cloudInit": userData != "", "cloudInitData": userData,
		"cloudInitMetaData": metadata,
	}, nil)
}

func (r *vmResource) configureGuest(ctx context.Context, m vmModel, vm sylveVM) error {
	userData, network := vm.CloudData, vm.CloudNetwork
	if !m.UserData.IsNull() {
		userData = m.UserData.ValueString()
	}
	if address := m.IPv4.ValueString(); address != "" {
		if len(vm.Networks) != 1 {
			return fmt.Errorf("static IPv4 configuration requires exactly one VM NIC")
		}
		nic := vm.Networks[0]
		macAddress := nic.MAC
		if macAddress == "" && nic.MACObject != nil && len(nic.MACObject.Entries) == 1 {
			macAddress = nic.MACObject.Entries[0].Value
		}
		mac, err := net.ParseMAC(macAddress)
		if err != nil {
			return fmt.Errorf("Sylve did not report a usable NIC MAC address")
		}
		network = fmt.Sprintf("version: 2\nethernets:\n  lan:\n    match:\n      macaddress: %q\n    dhcp4: false\n    addresses: [%s]\n", mac.String(), address)
		if gateway := m.Gateway.ValueString(); gateway != "" {
			network += fmt.Sprintf("    routes:\n      - to: default\n        via: %s\n", gateway)
		}
	}
	if address := m.IPv4.ValueString(); address != "" && userData == "" {
		userData = "#cloud-config\n{}\n"
	}
	if userData != vm.CloudData || network != vm.CloudNetwork {
		metadata := vm.CloudMetadata
		if metadata == "" {
			metadata = fmt.Sprintf("instance-id: sylve-%d\nlocal-hostname: %s\n", m.RID.ValueInt64(), m.Name.ValueString())
		}
		if err := r.client.call(ctx, http.MethodPut, m.apiPath()+"/options/cloud-init", map[string]string{
			"data": userData, "metadata": metadata, "networkConfig": network,
		}, nil); err != nil {
			return err
		}
	}
	if !m.TemplateID.IsNull() && !m.DiskSize.IsNull() {
		return r.client.call(ctx, http.MethodPost, m.apiPath()+"/storage", map[string]any{
			"attachType": "new", "name": fmt.Sprintf("tofu-data-%d", m.RID.ValueInt64()), "storageType": m.diskType(),
			"pool": m.DiskPool.ValueString(), "size": m.DiskSize.ValueInt64(), "emulation": "virtio-blk",
		}, nil)
	}
	return nil
}
