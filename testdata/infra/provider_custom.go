// An application-owned provider extension compiled in the lifecycle suite.
package main

import (
	"context"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
)

func customize(ext *Extensions) {
	ext.Transport = trackingTransport{}
	ext.DataSources = append(ext.DataSources, func() datasource.DataSource { return library{} })
}

type trackingTransport struct{}

func (trackingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	out.Header.Set("X-Library", "local")
	return http.DefaultTransport.RoundTrip(out)
}

type library struct{}

func (library) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_library"
}
func (library) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{Attributes: map[string]schema.Attribute{
		"name": schema.StringAttribute{Computed: true},
	}}
}
func (library) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), "local")...)
}
