package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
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
	Token    types.String `tfsdk:"token"`
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
	AuthType types.String `tfsdk:"auth_type"`
	CAFile   types.String `tfsdk:"ca_file"`
	Insecure types.Bool   `tfsdk:"insecure"`
}

func (*sylveProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "sylve"
	resp.Version = providerVersion
}

func (*sylveProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{Attributes: map[string]schema.Attribute{
		"endpoint":  schema.StringAttribute{Optional: true, Description: "Sylve origin or base URL ending in /api. Defaults to SYLVE_ENDPOINT. Plain HTTP requires insecure=true."},
		"token":     schema.StringAttribute{Optional: true, Sensitive: true, Description: "Sylve bearer token. Defaults to SYLVE_TOKEN."},
		"username":  schema.StringAttribute{Optional: true, Description: "Sylve or PAM username. Defaults to SYLVE_USERNAME."},
		"password":  schema.StringAttribute{Optional: true, Sensitive: true, Description: "Sylve or PAM password. Defaults to SYLVE_PASSWORD."},
		"auth_type": schema.StringAttribute{Optional: true, Description: "Authentication realm: sylve or pam. Defaults to SYLVE_AUTH_TYPE, then sylve."},
		"ca_file":   schema.StringAttribute{Optional: true, Description: "PEM file containing a trusted CA or self-signed certificate. Defaults to SYLVE_CA_FILE."},
		"insecure":  schema.BoolAttribute{Optional: true, Description: "Allow plain HTTP and skip TLS certificate verification. Defaults to SYLVE_INSECURE. Use only on a trusted management network."},
	}}
}

func envDefault(config types.String, env string) string {
	if config.IsNull() {
		return os.Getenv(env)
	}
	return config.ValueString()
}

func envDefaultBool(config types.Bool, env string) (bool, error) {
	if !config.IsNull() {
		return config.ValueBool(), nil
	}
	value := strings.TrimSpace(os.Getenv(env))
	if value == "" {
		return false, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false", env)
	}
	return parsed, nil
}

func (*sylveProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config providerConfig
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.Endpoint.IsUnknown() || config.Token.IsUnknown() || config.Username.IsUnknown() || config.Password.IsUnknown() || config.AuthType.IsUnknown() || config.CAFile.IsUnknown() || config.Insecure.IsUnknown() {
		resp.Diagnostics.AddError("Unknown Sylve provider configuration", "Provider connection and authentication attributes must be known before planning.")
		return
	}
	insecure, err := envDefaultBool(config.Insecure, "SYLVE_INSECURE")
	if err != nil {
		resp.Diagnostics.AddError("Invalid Sylve provider configuration", err.Error())
		return
	}
	client, err := newClient(clientConfig{
		Endpoint: envDefault(config.Endpoint, "SYLVE_ENDPOINT"),
		Token:    envDefault(config.Token, "SYLVE_TOKEN"),
		Username: envDefault(config.Username, "SYLVE_USERNAME"),
		Password: envDefault(config.Password, "SYLVE_PASSWORD"),
		AuthType: envDefault(config.AuthType, "SYLVE_AUTH_TYPE"),
		CAFile:   envDefault(config.CAFile, "SYLVE_CA_FILE"),
		Insecure: insecure,
	})
	if err != nil {
		resp.Diagnostics.AddError("Invalid Sylve provider configuration", err.Error())
		return
	}
	resp.ResourceData = client
	resp.DataSourceData = client
}

func (*sylveProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		func() resource.Resource { return &vmResource{} },
		func() resource.Resource { return &jailResource{} },
		func() resource.Resource { return &containerResource{} },
	}
}

func (*sylveProvider) DataSources(context.Context) []func() datasource.DataSource {
	dataSources := sylveDataSources()
	return append(dataSources, func() datasource.DataSource { return &containerDataSource{} })
}

type clientConfig struct {
	Endpoint, Token, Username, Password, AuthType, CAFile string
	Insecure                                              bool
}

func newClient(config clientConfig) (*sylveClient, error) {
	u, err := url.Parse(strings.TrimSpace(config.Endpoint))
	validScheme := u != nil && (u.Scheme == "https" || (u.Scheme == "http" && config.Insecure))
	if err != nil || !validScheme || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("set endpoint or SYLVE_ENDPOINT to a Sylve HTTPS URL without credentials, a query or fragment; plain HTTP also requires insecure=true")
	}
	token := strings.TrimSpace(config.Token)
	username, password := config.Username, config.Password
	authType := strings.TrimSpace(config.AuthType)
	if authType == "" {
		authType = "sylve"
	}
	if token == "" && (username == "" || password == "" || (authType != "sylve" && authType != "pam")) {
		return nil, fmt.Errorf("set SYLVE_TOKEN or both SYLVE_USERNAME and SYLVE_PASSWORD with auth type sylve or pam")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if config.CAFile != "" && config.Insecure {
		return nil, fmt.Errorf("ca_file and insecure cannot be used together")
	}
	if config.CAFile != "" {
		pem, err := os.ReadFile(config.CAFile)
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
	} else if config.Insecure && u.Scheme == "https" {
		// Explicit operator opt-in for private management endpoints with an untrusted certificate.
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec
	}
	base := strings.TrimRight(u.String(), "/")
	if !strings.HasSuffix(u.Path, "/api") && !strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/api") {
		base += "/api"
	}
	return &sylveClient{
		base: base, token: token, username: username, password: password, authType: authType,
		staticToken: token != "",
		http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}
