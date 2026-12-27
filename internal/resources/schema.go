package resources

import (
	"context"
	"fmt"
	"math"
	"net/netip"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"virtax-declarative/internal/client"
)

type Common struct {
	ID       types.String `tfsdk:"id"`
	Key      types.String `tfsdk:"resource_key"`
	Creation types.String `tfsdk:"creation_id"`
	Name     types.String `tfsdk:"name"`
	Labels   types.Map    `tfsdk:"labels"`
}

func (c *Common) base() *Common { return c }

type model interface{ base() *Common }
type networkModel struct {
	Common
	Range types.String `tfsdk:"range"`
}

type diskModel struct {
	Common
	Image types.String `tfsdk:"image"`
	Copy  types.String `tfsdk:"copy_from"`
	Empty types.Bool   `tfsdk:"empty"`
	Size  types.Int64  `tfsdk:"size_bytes"`
	Ready types.Bool   `tfsdk:"ready"`
}

type machineModel struct {
	Common
	Disk      types.String `tfsdk:"disk_id"`
	Network   types.String `tfsdk:"network_id"`
	Point     types.String `tfsdk:"point_id"`
	CPUs      types.Int64  `tfsdk:"cpus"`
	Memory    types.Int64  `tfsdk:"memory_bytes"`
	MaxCPUs   types.Int64  `tfsdk:"max_cpus"`
	MaxMemory types.Int64  `tfsdk:"max_memory_bytes"`
	Phase     types.String `tfsdk:"phase"`
	Address   types.String `tfsdk:"address"`
}

type pointModel struct {
	Common
	Machine  types.String `tfsdk:"machine_id"`
	Revision types.String `tfsdk:"revision"`
	Disks    types.Map    `tfsdk:"disks"`
	Ready    types.Bool   `tfsdk:"ready"`
}

type managed struct {
	kind  string
	blank func() model
	*client.Client
}

func Network() resource.Resource {
	return &managed{kind: "network", blank: func() model { return &networkModel{} }}
}

func Disk() resource.Resource {
	return &managed{kind: "disk", blank: func() model { return &diskModel{} }}
}

func Machine() resource.Resource {
	return &managed{kind: "machine", blank: func() model { return &machineModel{} }}
}

func Point() resource.Resource {
	return &managed{kind: "point", blank: func() model { return &pointModel{} }}
}

func (r *managed) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.kind
}

func (r *managed) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Invalid Virtax client", "Check provider configuration.")
		return
	}
	r.Client = c
}

func immutable(required bool) schema.StringAttribute {
	return schema.StringAttribute{Required: required, Optional: !required, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}}
}

func (r *managed) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	stable := schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
	a := map[string]schema.Attribute{
		"id": stable, "creation_id": stable, "resource_key": immutable(true),
		"name":   schema.StringAttribute{Required: true},
		"labels": schema.MapAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: mapdefault.StaticValue(types.MapValueMust(types.StringType, map[string]attr.Value{}))},
	}
	switch r.kind {
	case "network":
		a["range"] = immutable(false)
	case "disk":
		a["image"] = immutable(false)
		a["copy_from"] = immutable(false)
		a["empty"] = schema.BoolAttribute{Optional: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()}}
		a["size_bytes"] = schema.Int64Attribute{Optional: true, Computed: true}
		a["ready"] = schema.BoolAttribute{Computed: true}
	case "machine":
		a["disk_id"] = immutable(true)
		a["network_id"] = immutable(false)
		a["point_id"] = immutable(false)
		for _, k := range []string{"cpus", "memory_bytes"} {
			a[k] = schema.Int64Attribute{Optional: true, Computed: true}
		}
		for _, k := range []string{"max_cpus", "max_memory_bytes"} {
			a[k] = schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplaceIfConfigured()}}
		}
		a["phase"] = schema.StringAttribute{Computed: true}
		a["address"] = schema.StringAttribute{Computed: true}
	case "point":
		a["machine_id"] = immutable(true)
		a["revision"] = immutable(false)
		a["disks"] = schema.MapAttribute{Computed: true, ElementType: types.StringType, PlanModifiers: []planmodifier.Map{mapplanmodifier.UseStateForUnknown()}}
		a["ready"] = schema.BoolAttribute{Computed: true}
	}
	resp.Schema = schema.Schema{Attributes: a}
}

const (
	stackLabel    = "stack_id"
	keyLabel      = "resource_key"
	creationLabel = "creation_id"
)

func (r *managed) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	m := r.blank()
	resp.Diagnostics.Append(req.Config.Get(ctx, m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validate(m, &resp.Diagnostics)
}

func validate(m model, d *diag.Diagnostics) {
	check := func(s types.String) {
		if !s.IsUnknown() && !s.IsNull() && strings.TrimSpace(s.ValueString()) == "" {
			d.AddError("Empty value", "Names, keys and references must be nonempty.")
		}
	}
	check(m.base().Key)
	check(m.base().Name)
	// Counted in characters, as apply.rs: within_limits does.
	long := func(what, text string, most int) {
		if utf8.RuneCountInString(text) > most {
			d.AddError("Over a Virtax limit", fmt.Sprintf("%s can have at most %d characters.", what, most))
		}
	}
	long("name", m.base().Name.ValueString(), MaxName)
	long("resource_key", m.base().Key.ValueString(), MaxLabelValue)
	if n := len(m.base().Labels.Elements()); n > maxLabels {
		d.AddError("Over a Virtax limit", fmt.Sprintf("An object can have 64 labels and this provider uses three of them: set at most %d, not %d.", maxLabels, n))
	}
	for k, v := range m.base().Labels.Elements() {
		long("A label key", k, maxLabelKey)
		if text, ok := v.(types.String); ok {
			long("The value of label "+strconv.Quote(k), text.ValueString(), MaxLabelValue)
		}
		if k == stackLabel || k == keyLabel || k == creationLabel || v.IsNull() {
			d.AddError("Invalid label", "stack_id, resource_key and creation_id are reserved. Label values must be strings.")
		}
	}
	switch v := m.(type) {
	case *networkModel:
		if !v.Range.IsUnknown() && !v.Range.IsNull() {
			p, e := netip.ParsePrefix(v.Range.ValueString())
			if e != nil || !p.Addr().Is4() || p.Masked() != p {
				d.AddError("Invalid range", "Use an IPv4 network prefix with no host bits set.")
			}
		}
	case *diskModel:
		check(v.Image)
		check(v.Copy)
		if v.Empty.IsUnknown() || v.Image.IsUnknown() || v.Copy.IsUnknown() {
			return
		}
		if !v.Empty.IsNull() && !v.Empty.ValueBool() || v.sources() > 1 {
			d.AddError("Ambiguous disk source", "Specify exactly one of image, copy_from or empty = true for creation.")
		}
		if v.Empty.ValueBool() && v.Size.IsNull() || !v.Size.IsNull() && !v.Size.IsUnknown() && v.Size.ValueInt64() < 1 {
			d.AddError("Invalid disk size", "Use positive size_bytes. Empty disks require a size.")
		}
	case *machineModel:
		check(v.Disk)
		check(v.Network)
		check(v.Point)
		for _, n := range []types.Int64{v.CPUs, v.Memory, v.MaxCPUs, v.MaxMemory} {
			if !v.Point.IsUnknown() && !v.Point.IsNull() && !n.IsNull() && !n.IsUnknown() {
				d.AddError("Point determines machine shape", "Omit CPU, memory and maximums when point_id is set.")
				break
			}
			if !n.IsNull() && !n.IsUnknown() && n.ValueInt64() < 1 {
				d.AddError("Invalid shape", "CPU and memory values must be positive.")
			}
		}
		if v.CPUs.ValueInt64() > math.MaxUint32 || v.MaxCPUs.ValueInt64() > math.MaxUint32 || exceeds(v.CPUs, v.MaxCPUs) || exceeds(v.Memory, v.MaxMemory) {
			d.AddError("Shape exceeds limit", "CPU count must fit uint32. Requested size must fit the maximums.")
		} else if v.Point.IsNull() && !v.Memory.IsUnknown() && v.MaxMemory.ValueInt64() > 0 {
			// Virtax silently rounds such a maximum down (apply.rs: stepped), and
			// the configuration would then never match the machine.
			start := number(v.Memory, defaultMemory)
			if start > v.MaxMemory.ValueInt64() {
				d.AddAttributeError(path.Root("max_memory_bytes"), "Shape exceeds limit", fmt.Sprintf("max_memory_bytes is below the starting memory of %d bytes.", start))
			} else if hint := misstep(start, v.MaxMemory.ValueInt64()); hint != "" {
				d.AddAttributeError(path.Root("max_memory_bytes"), "Maximum memory off step", hint)
			}
		}
	case *pointModel:
		check(v.Machine)
	}
}

// Limits of apply.rs: LIMITS. Three of the 64 labels are the provider's own.
const (
	MaxName       = 128
	MaxLabelValue = 255
	maxLabelKey   = 63
	maxLabels     = 64 - 3
	memoryStep    = 128 << 20
	defaultMemory = 1 << 30
)

// misstep explains a memory size that is not a whole number of steps from another.
func misstep(from, to int64) string {
	off := (to - from) % memoryStep
	if off == 0 {
		return ""
	}
	if off < 0 {
		off += memoryStep
	}
	return fmt.Sprintf("Memory changes in steps of 128 MiB (134217728 bytes) counted from memory_bytes, here %d. %d is between two steps: use %d or %d.", from, to, to-off, to-off+memoryStep)
}

func exceeds(n, max types.Int64) bool {
	return max.ValueInt64() > 0 && n.ValueInt64() > max.ValueInt64()
}

func (v *diskModel) sources() int {
	n := 0
	if !v.Image.IsNull() {
		n++
	}
	if !v.Copy.IsNull() {
		n++
	}
	if v.Empty.ValueBool() {
		n++
	}
	return n
}

// importedKey marks, in private state, an object that entered state by import.
// Only ModifyPlan reads it, to refuse replacing what was meant to be kept.
const importedKey = "imported"

func (r *managed) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	m := r.blank()
	resp.Diagnostics.Append(req.Plan.Get(ctx, m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if req.State.Raw.IsNull() {
		if disk, ok := m.(*diskModel); ok && disk.sources() == 0 && !disk.Empty.IsUnknown() {
			resp.Diagnostics.AddError("Disk origin required", "Choose image, copy_from or empty = true to create a disk. Omit all three only for an existing import.")
		}
		return
	}
	old := r.blank()
	resp.Diagnostics.Append(req.State.Get(ctx, old)...)
	if resp.Diagnostics.HasError() {
		return
	}
	config := r.blank()
	resp.Diagnostics.Append(req.Config.Get(ctx, config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	replaced := replacements(old, m, config)
	switch v := m.(type) {
	case *diskModel:
		prior := old.(*diskModel)
		if !v.Size.IsUnknown() && !v.Size.IsNull() && v.Size.ValueInt64() < prior.Size.ValueInt64() {
			resp.Diagnostics.AddError("Disk shrink rejected", "size_bytes cannot be smaller than current capacity.")
		}
		if prior.sources() > 0 && v.sources() == 0 && !v.Empty.IsUnknown() {
			resp.Diagnostics.AddError("Disk origin removed", "Keep the original source in configuration. A replacement requires an explicit origin.")
		}
		if prior.sources() == 0 && v.sources() != 0 {
			resp.Diagnostics.AddError("Imported disk has unknown origin", "Omit source arguments to keep the imported disk. Adding a source would replace it.")
			return
		}
	case *machineModel:
		prior := old.(*machineModel)
		if v.MaxCPUs.IsUnknown() {
			v.MaxCPUs = prior.MaxCPUs
		}
		if v.MaxMemory.IsUnknown() {
			v.MaxMemory = prior.MaxMemory
		}
		if exceeds(v.CPUs, v.MaxCPUs) || exceeds(v.Memory, v.MaxMemory) {
			resp.Diagnostics.AddError("Resize exceeds machine limits", "Set explicit maximums when creating the machine.")
		} else if len(replaced) == 0 && v.Memory.ValueInt64() > 0 && prior.Memory.ValueInt64() > 0 {
			if hint := misstep(prior.Memory.ValueInt64(), v.Memory.ValueInt64()); hint != "" {
				resp.Diagnostics.AddAttributeError(path.Root("memory_bytes"), "Memory off step", hint)
			}
		}
	}
	imported, diags := req.Private.GetKey(ctx, importedKey)
	resp.Diagnostics.Append(diags...)
	if imported != nil && len(replaced) != 0 {
		resp.Diagnostics.AddError("Refusing to replace an imported "+r.kind, "This "+r.kind+" was imported to be kept, and the configuration would destroy and recreate it:\n\n  "+strings.Join(replaced, "\n  ")+"\n\nNothing was planned. To keep the "+r.kind+", make the configuration match. To replace it on purpose, make the configuration match first, destroy it with -target and its address, then restore the argument and apply.")
	}
}

// replacements names every argument whose planned value makes Virtax objects be
// replaced, with what to write to avoid it. It mirrors the schema's RequiresReplace.
func replacements(old, plan, config model) []string {
	var out []string
	text := func(name string, was, want types.String, unseen string) {
		switch {
		case was.Equal(want):
		case was.IsNull() && unseen != "":
			out = append(out, name+": "+unseen)
		case was.IsNull():
			out = append(out, name+": the object has none. Omit it")
		default:
			out = append(out, name+": the object has "+strconv.Quote(was.ValueString()))
		}
	}
	text("resource_key", old.base().Key, plan.base().Key, "")
	switch was := old.(type) {
	case *networkModel:
		text("range", was.Range, plan.(*networkModel).Range, "")
	case *diskModel:
		now := plan.(*diskModel)
		text("image", was.Image, now.Image, "")
		text("copy_from", was.Copy, now.Copy, "")
		if !was.Empty.Equal(now.Empty) {
			out = append(out, "empty: the origin of the disk is not known. Omit it")
		}
	case *machineModel:
		now, given := plan.(*machineModel), config.(*machineModel)
		text("disk_id", was.Disk, now.Disk, "")
		text("network_id", was.Network, now.Network, "")
		text("point_id", was.Point, now.Point, "Virtax does not report which Point a machine was forked from, so this cannot be verified. Omit it")
		if !given.MaxCPUs.IsNull() && !was.MaxCPUs.Equal(now.MaxCPUs) {
			out = append(out, fmt.Sprintf("max_cpus: the machine has %d", was.MaxCPUs.ValueInt64()))
		}
		if !given.MaxMemory.IsNull() && !was.MaxMemory.Equal(now.MaxMemory) {
			out = append(out, fmt.Sprintf("max_memory_bytes: the machine has %d", was.MaxMemory.ValueInt64()))
		}
	case *pointModel:
		now := plan.(*pointModel)
		text("machine_id", was.Machine, now.Machine, "")
		text("revision", was.Revision, now.Revision, "this value lives only in configuration, so Virtax cannot confirm that the Point was captured for it. Omit it")
	}
	return out
}
