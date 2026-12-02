package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type sylveProvider struct{}

type providerConfig struct {
	Endpoint types.String `tfsdk:"endpoint"`
	CAFile   types.String `tfsdk:"ca_file"`
}

func (*sylveProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "sylve"
	resp.Version = "0.2.0"
}

func (*sylveProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{Attributes: map[string]schema.Attribute{
		"endpoint": schema.StringAttribute{Optional: true, Description: "Sylve HTTPS origin or base URL ending in /api. Defaults to SYLVE_ENDPOINT."},
		"ca_file":  schema.StringAttribute{Optional: true, Description: "PEM file containing a trusted CA or self-signed certificate. Defaults to SYLVE_CA_FILE."},
	}}
}

func envDefault(config types.String, env string) string {
	if config.IsNull() {
		return os.Getenv(env)
	}
	return config.ValueString()
}

func (*sylveProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config providerConfig
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.Endpoint.IsUnknown() || config.CAFile.IsUnknown() {
		resp.Diagnostics.AddError("Unknown Sylve provider configuration", "The endpoint and CA file must be known before planning.")
		return
	}
	client, err := newClient(envDefault(config.Endpoint, "SYLVE_ENDPOINT"), envDefault(config.CAFile, "SYLVE_CA_FILE"))
	if err != nil {
		resp.Diagnostics.AddError("Invalid Sylve provider configuration", err.Error())
		return
	}
	resp.ResourceData = client
}

func (*sylveProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{func() resource.Resource { return &vmResource{} }, func() resource.Resource { return &jailResource{} }}
}

func (*sylveProvider) DataSources(context.Context) []func() datasource.DataSource {
	return nil
}

func newClient(endpoint, caFile string) (*sylveClient, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("set endpoint or SYLVE_ENDPOINT to a Sylve HTTPS URL without credentials, a query or fragment")
	}
	token := strings.TrimSpace(os.Getenv("SYLVE_TOKEN"))
	username, password := os.Getenv("SYLVE_USERNAME"), os.Getenv("SYLVE_PASSWORD")
	authType := os.Getenv("SYLVE_AUTH_TYPE")
	if authType == "" {
		authType = "sylve"
	}
	if token == "" && (username == "" || password == "" || (authType != "sylve" && authType != "pam")) {
		return nil, fmt.Errorf("set SYLVE_TOKEN or both SYLVE_USERNAME and SYLVE_PASSWORD with auth type sylve or pam")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read CA file: %w", err)
		}
		roots, err := x509.SystemCertPool()
		if err != nil {
			return nil, fmt.Errorf("load system trust store: %w", err)
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("CA file contains no valid PEM certificates")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	}
	base := strings.TrimRight(u.String(), "/")
	if !strings.HasSuffix(u.Path, "/api") && !strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/api") {
		base += "/api"
	}
	return &sylveClient{
		base: base, token: token, username: username, password: password, authType: authType,
		http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}
