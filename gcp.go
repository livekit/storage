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

package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"cloud.google.com/go/storage"
	"github.com/googleapis/gax-go/v2"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"golang.org/x/oauth2/jwt"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
	htransport "google.golang.org/api/transport/http"
)

const storageScope = "https://www.googleapis.com/auth/devstorage.read_write"

func wrapGCPError(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *googleapi.Error
	var code string
	if errors.As(err, &apiErr) && len(apiErr.Errors) > 0 {
		code = apiErr.Errors[0].Reason
	}
	if errors.Is(err, storage.ErrBucketNotExist) || errors.Is(err, storage.ErrObjectNotExist) {
		return &ErrorWithStatusCode{
			Err:        err,
			StatusCode: http.StatusNotFound,
			Code:       code,
		}
	}
	if apiErr != nil {
		return &ErrorWithStatusCode{
			Err:        err,
			StatusCode: apiErr.Code,
			Code:       code,
		}
	}
	// A token request the credentials' token endpoint refused.
	var tokenErr *oauth2.RetrieveError
	if errors.As(err, &tokenErr) && tokenErr.Response != nil {
		return &ErrorWithStatusCode{
			Err:        err,
			StatusCode: tokenErr.Response.StatusCode,
			Code:       tokenErrorCode(tokenErr),
		}
	}
	return err
}

// tokenErrorCode is the OAuth error code of a refused token request, such as
// invalid_grant, which the JWT flow leaves in the response body.
func tokenErrorCode(err *oauth2.RetrieveError) string {
	if err.ErrorCode != "" {
		return err.ErrorCode
	}
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(err.Body, &body)
	return body.Error
}

type gcpStorage struct {
	conf   *GCPConfig
	client *storage.Client
	// signer is CredentialsJSON's service account, which signs URLs: with the
	// credentials passed as a token source, the SDK finds no signer of its own
	// off GCE.
	signer *jwt.Config
}

func NewGCP(conf *GCPConfig) (Storage, error) {
	u := &gcpStorage{
		conf: conf,
	}

	// An http:// endpoint is an emulator, which takes no credentials; any other
	// endpoint, such as Private Service Connect, keeps them.
	emulator := strings.HasPrefix(conf.Endpoint, "http://")
	if os.Getenv("GOOGLE_API_USE_CLIENT_CERTIFICATE") == "true" && conf.BlockPrivateAddresses {
		return nil, errors.New("block_private_addresses needs this package's transport, which GOOGLE_API_USE_CLIENT_CERTIFICATE replaces")
	}
	setProxy, err := proxySetter(conf.ProxyConfig)
	if err != nil {
		return nil, err
	}
	t := transportWithTimeouts(http.DefaultTransport, conf.BlockPrivateAddresses)
	setProxy(t)

	var opts []option.ClientOption
	if conf.CredentialsJSON != "" {
		jwtConfig, err := google.JWTConfigFromJSON([]byte(conf.CredentialsJSON), storageScope)
		if err != nil {
			return nil, err
		}
		u.signer = jwtConfig
		if !emulator {
			// Tokens are fetched through the same transport, so with the proxy
			// and timeouts, not through http.DefaultClient.
			tokens := &http.Client{Transport: t, Timeout: time.Minute}
			opts = append(opts, option.WithTokenSource(jwtConfig.TokenSource(context.WithValue(context.Background(), oauth2.HTTPClient, tokens))))
		}
	}
	if conf.Endpoint != "" {
		opts = append(opts, option.WithEndpoint(strings.TrimSuffix(conf.Endpoint, "/")+"/storage/v1/"))
	}
	if emulator {
		opts = append(opts, option.WithoutAuthentication())
	}

	// The client sends through t, with the SDK's auth added on top. The SDK
	// chooses a client certificate and the mTLS endpoint only on a transport of
	// its own, so where GOOGLE_API_USE_CLIENT_CERTIFICATE asks for them, the
	// client keeps the SDK's, without this package's timeouts and proxy.
	ctx := context.Background()
	if os.Getenv("GOOGLE_API_USE_CLIENT_CERTIFICATE") != "true" {
		authed, err := htransport.NewTransport(ctx, t, append(opts, option.WithScopes(storage.ScopeFullControl, "https://www.googleapis.com/auth/cloud-platform"))...)
		if err != nil {
			return nil, err
		}
		opts = append(opts, option.WithHTTPClient(&http.Client{Transport: authed}))
	}
	if u.client, err = storage.NewClient(ctx, opts...); err != nil {
		return nil, err
	}
	u.client.SetRetry(storage.WithErrorFunc(gcsShouldRetry))
	return u, nil
}

// gcsShouldRetry is the SDK's predicate plus the errors with which Go's HTTP/2
// client ends every request on a connection it is closing. Such a request may
// have been received, which an overwrite or a precondition tolerates.
func gcsShouldRetry(err error) bool {
	if err == nil {
		return false
	}
	if storage.ShouldRetry(err) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "http2: client connection force closed") ||
		strings.Contains(msg, "http2: server sent GOAWAY and closed the connection")
}

func (s *gcpStorage) UploadFile(ctx context.Context, storagePath, filepath string, opts PutOptions) (string, int64, error) {
	file, err := os.Open(filepath)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return "", 0, err
	}
	if err = s.UploadObject(ctx, storagePath, file, opts); err != nil {
		return "", 0, err
	}
	return s.location(storagePath), stat.Size(), nil
}

func (s *gcpStorage) DownloadFile(ctx context.Context, storagePath, filepath string) (int64, error) {
	return downloadFile(filepath, func(f *os.File) (int64, error) {
		return s.DownloadObject(ctx, storagePath, f)
	})
}

func (s *gcpStorage) location(storagePath string) string {
	return (&url.URL{
		Scheme: "https",
		Host:   s.conf.Bucket + ".storage.googleapis.com",
		Path:   storagePath,
	}).String()
}

func (s *gcpStorage) PresignedURL(_ context.Context, storagePath string, expiration time.Duration) (string, error) {
	opts := &storage.SignedURLOptions{
		Method:  "GET",
		Expires: time.Now().Add(expiration),
	}
	// A V2 URL, which has no limit on its expiry, is always https; an http://
	// emulator takes V4, which signs for at most 7 days. A private endpoint,
	// such as Private Service Connect, is not where the URL's reader is, so it
	// names the public host, as location does.
	if strings.HasPrefix(s.conf.Endpoint, "http://") {
		opts.Scheme = storage.SigningSchemeV4
		opts.Insecure = true
	} else if s.conf.Endpoint != "" {
		opts.Hostname = "storage.googleapis.com"
	}
	if s.signer != nil {
		opts.GoogleAccessID = s.signer.Email
		opts.PrivateKey = s.signer.PrivateKey
	}
	// Without a key of its own, signing calls IAM, which the SDK otherwise
	// retries until the call's context ends, and SignedURL takes none.
	u, err := s.client.Bucket(s.conf.Bucket).Retryer(storage.WithMaxAttempts(5)).SignedURL(storagePath, opts)
	if err != nil {
		return "", wrapGCPError(err)
	}
	return u, nil
}

func (s *gcpStorage) object(storagePath string) *storage.ObjectHandle {
	return s.client.Bucket(s.conf.Bucket).Object(storagePath)
}

// PutObject sizes the upload buffer to data, so a small put sends one request
// without a full chunk's allocation.
func (s *gcpStorage) PutObject(ctx context.Context, storagePath string, data []byte, opts PutOptions) error {
	return s.write(ctx, storagePath, bytes.NewReader(data), opts, min(len(data)+1, googleapi.DefaultUploadChunkSize))
}

// UploadObject sends body in resumable chunks; IfAbsent is a precondition on
// the whole upload, so it is atomic here.
func (s *gcpStorage) UploadObject(ctx context.Context, storagePath string, body io.Reader, opts PutOptions) error {
	return s.write(ctx, storagePath, body, opts, googleapi.DefaultUploadChunkSize)
}

// gcsRetryAlways retries a call the SDK would not, as it is not idempotent
// on its own: an overwrite, or a delete, where a missing object counts as
// deleted.
var gcsRetryAlways = []storage.RetryOption{
	storage.WithBackoff(gax.Backoff{Initial: 100 * time.Millisecond, Max: 5 * time.Second, Multiplier: 2}),
	storage.WithMaxAttempts(5),
	storage.WithPolicy(storage.RetryAlways),
}

func (s *gcpStorage) write(ctx context.Context, storagePath string, body io.Reader, opts PutOptions, chunkSize int) error {
	obj := s.object(storagePath)
	if opts.IfAbsent {
		// Conditional, so the SDK retries it by default.
		obj = obj.If(storage.Conditions{DoesNotExist: true})
	} else {
		obj = obj.Retryer(gcsRetryAlways...)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := obj.NewWriter(ctx)
	w.ContentType = opts.ContentType
	w.ChunkSize = chunkSize
	// The SDK gives up retrying a chunk after 32s, which a 16 MiB chunk on a
	// slow link takes to send; past the idle timeout, a stalled one is retried.
	w.ChunkRetryDeadline = 2 * idleTimeout
	if _, err := io.Copy(w, body); err != nil {
		// Cancelling aborts the upload; Close would store what was sent.
		cancel()
		return s.writeError(err, opts.IfAbsent)
	}
	return s.writeError(w.Close(), opts.IfAbsent)
}

// writeError maps a failed precondition to ErrExists only where IfAbsent
// set one: GCS answers other refusals with 412 too.
func (s *gcpStorage) writeError(err error, ifAbsent bool) error {
	var apiErr *googleapi.Error
	if ifAbsent && errors.As(err, &apiErr) && apiErr.Code == http.StatusPreconditionFailed {
		return fmt.Errorf("%w: %w", ErrExists, wrapGCPError(err))
	}
	return wrapGCPObjectError(err)
}

func (s *gcpStorage) GetObject(ctx context.Context, storagePath string) ([]byte, error) {
	return getObject(ctx, s, storagePath)
}

func (s *gcpStorage) GetObjectRange(ctx context.Context, storagePath string, offset, length int64) ([]byte, error) {
	if offset < 0 || length <= 0 {
		return nil, fmt.Errorf("storage: invalid range offset %d length %d", offset, length)
	}
	r, err := s.object(storagePath).NewRangeReader(ctx, offset, length)
	var apiErr *googleapi.Error
	if errors.As(err, &apiErr) && apiErr.Code == http.StatusRequestedRangeNotSatisfiable {
		return []byte{}, nil
	}
	if err != nil {
		return nil, wrapGCPObjectError(err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	return data, wrapGCPObjectError(err)
}

func (s *gcpStorage) DownloadObject(ctx context.Context, storagePath string, w io.Writer) (int64, error) {
	r, err := s.object(storagePath).NewReader(ctx)
	if err != nil {
		return 0, wrapGCPObjectError(err)
	}
	defer r.Close()
	n, err := io.Copy(w, r)
	return n, wrapGCPObjectError(err)
}

func (s *gcpStorage) ObjectExists(ctx context.Context, storagePath string) (bool, error) {
	_, err := s.object(storagePath).Attrs(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return false, nil
	}
	return err == nil, wrapGCPObjectError(err)
}

func (s *gcpStorage) ObjectSize(ctx context.Context, storagePath string) (int64, error) {
	attrs, err := s.object(storagePath).Attrs(ctx)
	if err != nil {
		return 0, wrapGCPObjectError(err)
	}
	return attrs.Size, nil
}

func (s *gcpStorage) ListObjects(ctx context.Context, prefix string) ([]string, error) {
	q := &storage.Query{Prefix: prefix}
	if err := q.SetAttrSelection([]string{"Name"}); err != nil {
		return nil, err
	}
	it := s.client.Bucket(s.conf.Bucket).Objects(ctx, q)
	var keys []string
	for {
		attrs, err := it.Next()
		if errors.Is(err, iterator.Done) {
			slices.Sort(keys)
			return keys, nil
		}
		if err != nil {
			return nil, wrapGCPObjectError(err)
		}
		keys = append(keys, attrs.Name)
	}
}

func (s *gcpStorage) DeleteObjects(ctx context.Context, storagePaths []string) error {
	return deleteEach(ctx, storagePaths, func(ctx context.Context, p string) error {
		if err := s.object(p).Retryer(gcsRetryAlways...).Delete(ctx); err != nil && !errors.Is(err, storage.ErrObjectNotExist) {
			return wrapGCPObjectError(err)
		}
		return nil
	})
}

func wrapGCPObjectError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, storage.ErrObjectNotExist) {
		return fmt.Errorf("%w: %w", ErrNotFound, wrapGCPError(err))
	}
	return wrapGCPError(err)
}
