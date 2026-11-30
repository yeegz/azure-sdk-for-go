// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package service_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azdatalake/directory"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azdatalake/file"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azdatalake/filesystem"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azdatalake/service"
	"github.com/stretchr/testify/require"
)

const audienceTestAudience = "https://fakeaccount.blob.core.windows.net"

// scopeCredential records the scopes of every token request.
type scopeCredential struct {
	mu     sync.Mutex
	scopes []string
}

func (c *scopeCredential) GetToken(_ context.Context, opts policy.TokenRequestOptions) (azcore.AccessToken, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.scopes = append(c.scopes, strings.Join(opts.Scopes, " "))
	return azcore.AccessToken{Token: "fake-token", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

// okTransport answers every request with an empty 200 response and records the hosts it was sent to.
type okTransport struct {
	mu    sync.Mutex
	hosts []string
}

func (t *okTransport) Do(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	t.hosts = append(t.hosts, req.URL.Host)
	t.mu.Unlock()
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Length": []string{"0"}},
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    req,
	}, nil
}

// TestClientsUseAudienceForBlobRequests is a regression test for the data lake clients dropping
// ClientOptions.Audience when they build the azblob client they use for the blob endpoint, so
// that blob requests asked for a token for the default storage scope.
func TestClientsUseAudienceForBlobRequests(t *testing.T) {
	const dfsURL = "https://fakeaccount.dfs.core.windows.net/"
	ctx := context.Background()
	newOptions := func(tr *okTransport) azcore.ClientOptions {
		return azcore.ClientOptions{Transport: tr, Retry: policy.RetryOptions{MaxRetries: -1}}
	}

	tests := map[string]func(t *testing.T, cred azcore.TokenCredential, tr *okTransport) error{
		"service": func(t *testing.T, cred azcore.TokenCredential, tr *okTransport) error {
			c, err := service.NewClient(dfsURL, cred, &service.ClientOptions{ClientOptions: newOptions(tr), Audience: audienceTestAudience})
			require.NoError(t, err)
			_, err = c.GetProperties(ctx, nil)
			return err
		},
		"filesystem": func(t *testing.T, cred azcore.TokenCredential, tr *okTransport) error {
			c, err := filesystem.NewClient(dfsURL+"fs", cred, &filesystem.ClientOptions{ClientOptions: newOptions(tr), Audience: audienceTestAudience})
			require.NoError(t, err)
			_, err = c.GetProperties(ctx, nil)
			return err
		},
		"directory": func(t *testing.T, cred azcore.TokenCredential, tr *okTransport) error {
			c, err := directory.NewClient(dfsURL+"fs/dir", cred, &directory.ClientOptions{ClientOptions: newOptions(tr), Audience: audienceTestAudience})
			require.NoError(t, err)
			_, err = c.SetMetadata(ctx, map[string]*string{}, nil)
			return err
		},
		"file": func(t *testing.T, cred azcore.TokenCredential, tr *okTransport) error {
			c, err := file.NewClient(dfsURL+"fs/dir/file", cred, &file.ClientOptions{ClientOptions: newOptions(tr), Audience: audienceTestAudience})
			require.NoError(t, err)
			_, err = c.SetMetadata(ctx, map[string]*string{}, nil)
			return err
		},
		"directory.NewFileClient": func(t *testing.T, cred azcore.TokenCredential, tr *okTransport) error {
			d, err := directory.NewClient(dfsURL+"fs/dir", cred, &directory.ClientOptions{ClientOptions: newOptions(tr), Audience: audienceTestAudience})
			require.NoError(t, err)
			c, err := d.NewFileClient("file")
			require.NoError(t, err)
			_, err = c.SetMetadata(ctx, map[string]*string{}, nil)
			return err
		},
		"directory.NewSubdirectoryClient": func(t *testing.T, cred azcore.TokenCredential, tr *okTransport) error {
			d, err := directory.NewClient(dfsURL+"fs/dir", cred, &directory.ClientOptions{ClientOptions: newOptions(tr), Audience: audienceTestAudience})
			require.NoError(t, err)
			c, err := d.NewSubdirectoryClient("sub")
			require.NoError(t, err)
			_, err = c.SetMetadata(ctx, map[string]*string{}, nil)
			return err
		},
	}
	for name, run := range tests {
		t.Run(name, func(t *testing.T) {
			cred := &scopeCredential{}
			tr := &okTransport{}
			require.NoError(t, run(t, cred, tr))
			require.Equal(t, []string{"fakeaccount.blob.core.windows.net"}, tr.hosts, "the call goes to the blob endpoint")
			require.Equal(t, []string{audienceTestAudience + "/.default"}, cred.scopes)
		})
	}
}
