// Copyright 2024 LiveKit, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package config

import (
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
)

// Config is implemented by every provider config in this package. The marker
// method keeps storage.New's argument type-checked while letting these structs
// live in a package that pulls in no provider SDKs.
type Config interface {
	storageConfig()
}

type AliOSSConfig struct {
	AccessKey string `yaml:"access_key,omitempty"`
	Secret    string `yaml:"secret,omitempty"`
	Endpoint  string `yaml:"endpoint,omitempty"`
	Bucket    string `yaml:"bucket,omitempty"`

	// BlockPrivateAddresses refuses connections to loopback, private, link-local
	// and other internal addresses, and ignores proxy environment variables.
	BlockPrivateAddresses bool `yaml:"block_private_addresses,omitempty"`
}

func (*AliOSSConfig) storageConfig() {}

type AzureConfig struct {
	AccountName     string                 `yaml:"account_name,omitempty"` // (env AZURE_STORAGE_ACCOUNT)
	AccountKey      string                 `yaml:"account_key,omitempty"`  // (env AZURE_STORAGE_KEY)
	ContainerName   string                 `yaml:"container_name,omitempty"`
	TokenCredential azcore.TokenCredential `yaml:"-"` // required for presigned url generation
	// SASToken is a shared access signature (SAS), used when AccountKey is
	// empty and TokenCredential is not set. It cannot sign presigned URLs.
	SASToken string `yaml:"sas_token,omitempty"`
	// Endpoint replaces the service URL https://<account>.blob.core.windows.net/,
	// e.g. an emulator's http://localhost:4577/<account>/.
	Endpoint string `yaml:"endpoint,omitempty"`

	// BlockPrivateAddresses refuses connections to loopback, private, link-local
	// and other internal addresses, and ignores proxy environment variables.
	BlockPrivateAddresses bool `yaml:"block_private_addresses,omitempty"`
}

func (*AzureConfig) storageConfig() {}

type GCPConfig struct {
	CredentialsJSON string       `yaml:"credentials_json,omitempty"` // (env GOOGLE_APPLICATION_CREDENTIALS)
	Bucket          string       `yaml:"bucket,omitempty"`
	ProxyConfig     *ProxyConfig `yaml:"proxy_config,omitempty"`
	// Endpoint replaces https://storage.googleapis.com, e.g. a Private Service
	// Connect endpoint. An http:// one is taken for an emulator, such as
	// http://localhost:4588, and gets no credentials; CredentialsJSON still
	// signs URLs.
	Endpoint string `yaml:"endpoint,omitempty"`

	// BlockPrivateAddresses refuses connections to loopback, private, link-local
	// and other internal addresses, and ignores proxy environment variables. With
	// a ProxyConfig, only the proxy's address is checked, not the destinations it
	// connects to. Not supported with GOOGLE_API_USE_CLIENT_CERTIFICATE=true,
	// where creating the client fails.
	BlockPrivateAddresses bool `yaml:"block_private_addresses,omitempty"`
}

func (*GCPConfig) storageConfig() {}

type LocalConfig struct {
	StorageDir string `yaml:"storage_dir,omitempty"`
}

func (*LocalConfig) storageConfig() {}

type OCIConfig struct {
	TenancyOCID          string `yaml:"tenancy_ocid,omitempty"`
	UserOCID             string `yaml:"user_ocid,omitempty"`
	Fingerprint          string `yaml:"fingerprint,omitempty"`
	PrivateKey           string `yaml:"private_key,omitempty"` // PEM contents, not a path
	PrivateKeyPassphrase string `yaml:"private_key_passphrase,omitempty"`

	// Requires OCI_RESOURCE_PRINCIPAL_VERSION and OCI_RESOURCE_PRINCIPAL_REGION to be set in the environment.
	UseWorkloadIdentity bool `yaml:"use_workload_identity,omitempty"`

	Region        string `yaml:"region,omitempty"`
	Namespace     string `yaml:"namespace,omitempty"`      // discovered via GetNamespace when empty
	CompartmentID string `yaml:"compartment_id,omitempty"` // only used for cross-tenancy namespace lookup
	Bucket        string `yaml:"bucket,omitempty"`
	Endpoint      string `yaml:"endpoint,omitempty"` // overrides the derived regional endpoint

	// BlockPrivateAddresses refuses connections to loopback, private, link-local
	// and other internal addresses, and ignores proxy environment variables. It
	// does not cover the workload identity token request.
	BlockPrivateAddresses bool `yaml:"block_private_addresses,omitempty"`
}

func (*OCIConfig) storageConfig() {}

type S3Config struct {
	AccessKey            string       `yaml:"access_key,omitempty"`
	Secret               string       `yaml:"secret,omitempty"`
	SessionToken         string       `yaml:"session_token,omitempty"`
	AssumeRoleARN        string       `yaml:"assume_role_arn,omitempty"`         // ARN of the role to assume for file upload. Egress will make an AssumeRole API call using the provided access_key and secret to assume that role
	AssumeRoleExternalID string       `yaml:"assume_role_external_id,omitempty"` // ExternalID to use when assuming role for upload
	Region               string       `yaml:"region,omitempty"`
	Endpoint             string       `yaml:"endpoint,omitempty"`
	Bucket               string       `yaml:"bucket,omitempty"`
	ForcePathStyle       bool         `yaml:"force_path_style,omitempty"`
	ProxyConfig          *ProxyConfig `yaml:"proxy_config,omitempty"`

	MaxRetries    int           `yaml:"max_retries,omitempty"`
	MaxRetryDelay time.Duration `yaml:"max_retry_delay,omitempty"`
	MinRetryDelay time.Duration `yaml:"min_retry_delay,omitempty"`

	Metadata           map[string]string `yaml:"metadata,omitempty"`
	Tagging            string            `yaml:"tagging,omitempty"`
	ContentDisposition string            `yaml:"content_disposition,omitempty"`

	// BlockPrivateAddresses refuses connections to loopback, private, link-local
	// and other internal addresses, and ignores proxy environment variables. With
	// a ProxyConfig, only the proxy's address is checked, not the destinations it
	// connects to. Credentials from instance or container metadata are refused too.
	BlockPrivateAddresses bool `yaml:"block_private_addresses,omitempty"`
}

func (*S3Config) storageConfig() {}

type ProxyConfig struct {
	URL      string `yaml:"url,omitempty"`
	Username string `yaml:"username,omitempty"`
	Password string `yaml:"password,omitempty"`
}
