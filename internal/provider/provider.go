package provider

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"virtax-declarative/internal/client"
	"virtax-declarative/internal/resources"
)

type virtax struct{}

func New() provider.Provider { return &virtax{} }
func (*virtax) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "virtax"
	resp.Version = "0.1.0"
}

func (*virtax) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{Attributes: map[string]schema.Attribute{
		"stack_id": schema.StringAttribute{Required: true, Description: "Stable, unique owner for this state."},
		"timeout":  schema.StringAttribute{Optional: true, Description: "Maximum duration of a resource operation, e.g. 5m."},
	}}
}

func (*virtax) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config struct {
		Stack   types.String `tfsdk:"stack_id"`
		Timeout types.String `tfsdk:"timeout"`
	}
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if strings.TrimSpace(config.Stack.ValueString()) == "" {
		resp.Diagnostics.AddError("Missing stack_id", "Set a known, nonempty stack_id.")
		return
	}
	if utf8.RuneCountInString(config.Stack.ValueString()) > resources.MaxLabelValue {
		resp.Diagnostics.AddError("stack_id too long", "stack_id is written as a label value, which Virtax limits to 255 characters.")
		return
	}
	timeout := 5 * time.Minute
	if !config.Timeout.IsNull() {
		var err error
		timeout, err = time.ParseDuration(config.Timeout.ValueString())
		if err != nil || timeout < time.Second {
			resp.Diagnostics.AddError("Invalid timeout", "Use a Go duration of at least 1s.")
			return
		}
	}
	c, err := client.New(config.Stack.ValueString(), timeout)
	if err != nil {
		resp.Diagnostics.AddError("Cannot configure Virtax", err.Error())
		return
	}
	resp.ResourceData = c
}

func (*virtax) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{resources.Network, resources.Disk, resources.Machine, resources.Point}
}

func (*virtax) DataSources(context.Context) []func() datasource.DataSource { return nil }
