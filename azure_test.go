// Copyright 2026 LiveKit, Inc.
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

package storage

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/stretchr/testify/require"
)

type fakeTokenCredential struct{ name string }

func (fakeTokenCredential) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: "token", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

func TestAzureCredential(t *testing.T) {
	var calls int
	defaultCredential := fakeTokenCredential{name: "default"}
	newCredential := newDefaultAzureCredential
	t.Cleanup(func() { newDefaultAzureCredential = newCredential })
	newDefaultAzureCredential = func() (azcore.TokenCredential, error) {
		calls++
		return defaultCredential, nil
	}

	configured := fakeTokenCredential{name: "configured"}
	key := base64.StdEncoding.EncodeToString([]byte("key"))
	cases := []struct {
		name      string
		conf      AzureConfig
		wantToken azcore.TokenCredential
	}{
		{
			name:      "no key or credential uses the default credential",
			conf:      AzureConfig{AccountName: "account", ContainerName: "container"},
			wantToken: defaultCredential,
		},
		{
			name: "key",
			conf: AzureConfig{AccountName: "account", AccountKey: key, ContainerName: "container"},
		},
		{
			name:      "configured credential",
			conf:      AzureConfig{AccountName: "account", ContainerName: "container", TokenCredential: configured},
			wantToken: configured,
		},
		{
			name:      "key and configured credential",
			conf:      AzureConfig{AccountName: "account", AccountKey: key, ContainerName: "container", TokenCredential: configured},
			wantToken: configured,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls = 0
			original := tc.conf

			s, err := NewAzure(&tc.conf)
			require.NoError(t, err)
			require.Equal(t, tc.wantToken, s.(*azureBLOBStorage).token)
			require.Equal(t, tc.wantToken == defaultCredential, calls == 1)
			require.Equal(t, original, tc.conf, "the config was modified")
		})
	}
}

func TestAzureDefaultCredentialError(t *testing.T) {
	newCredential := newDefaultAzureCredential
	t.Cleanup(func() { newDefaultAzureCredential = newCredential })
	newDefaultAzureCredential = func() (azcore.TokenCredential, error) {
		return nil, errors.New("no identity")
	}

	_, err := NewAzure(&AzureConfig{AccountName: "account", ContainerName: "container"})
	require.ErrorContains(t, err, "no identity")
}

func TestUserDelegationKeyTimes(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	start, expiry := userDelegationKeyTimes(now, time.Hour)
	require.Equal(t, now.Add(-15*time.Minute), start)
	require.Equal(t, now.Add(time.Hour), expiry)

	start, expiry = userDelegationKeyTimes(now, 7*24*time.Hour)
	require.Equal(t, now.Add(maxUserDelegationExpiration), expiry)
	require.Less(t, expiry.Sub(start), 7*24*time.Hour, "Azure refuses keys valid for more than seven days")
}
