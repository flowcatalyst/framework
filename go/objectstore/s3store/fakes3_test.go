package s3store_test

import (
	"crypto/md5" //nolint:gosec // S3's ETag of a part is its MD5; nothing is protected by it
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// The parts of the in-process S3 that the capabilities need: presigned-request verification,
// ListObjectsV2 and the multipart calls.

type fakeUpload struct {
	key, contentType string
	initiated        time.Time
	parts            map[int][]byte
}

func etagOf(b []byte) string {
	sum := md5.Sum(b) //nolint:gosec // as above
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// verifyPresigned recomputes the signature of a request signed in its query string, with the SDK's
// own signer and the test credentials, from the request as it arrived: its method, host, path,
// remaining query and the headers the URL says were signed. It returns "" when the signature
// matches and the URL has not expired, else the S3 error code.
func verifyPresigned(r *http.Request) string {
	q := r.URL.Query()
	at, err := time.Parse("20060102T150405Z", q.Get("X-Amz-Date"))
	seconds, err2 := strconv.Atoi(q.Get("X-Amz-Expires"))
	if err != nil || err2 != nil {
		return "AuthorizationQueryParametersError"
	}
	if time.Now().After(at.Add(time.Duration(seconds) * time.Second)) {
		return "AccessDenied" // S3: "Request has expired"
	}
	rest := url.Values{}
	for name, vs := range q {
		switch name {
		case "X-Amz-Algorithm", "X-Amz-Credential", "X-Amz-Date", "X-Amz-SignedHeaders", "X-Amz-Signature":
		default:
			rest[name] = vs
		}
	}
	u := url.URL{Scheme: "http", Host: r.Host, Path: r.URL.Path, RawQuery: rest.Encode()}
	again, err := http.NewRequestWithContext(r.Context(), r.Method, u.String(), nil)
	if err != nil {
		return "InvalidRequest"
	}
	for name := range strings.SplitSeq(q.Get("X-Amz-SignedHeaders"), ";") {
		switch name {
		case "host":
		case "content-length":
			again.ContentLength = r.ContentLength
		default:
			again.Header.Set(name, r.Header.Get(name))
		}
	}
	creds := aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"}
	signed, _, err := v4.NewSigner().PresignHTTP(r.Context(), creds, again, "UNSIGNED-PAYLOAD", "s3", "us-east-1", at,
		func(o *v4.SignerOptions) { o.DisableURIPathEscaping = true })
	if err != nil {
		return "InvalidRequest"
	}
	want, err := url.Parse(signed)
	if err != nil || want.Query().Get("X-Amz-Signature") != q.Get("X-Amz-Signature") ||
		want.Query().Get("X-Amz-SignedHeaders") != q.Get("X-Amz-SignedHeaders") {
		return "SignatureDoesNotMatch"
	}
	return ""
}

func xmlAnswer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(200)
	_ = xml.NewEncoder(w).Encode(v)
}

type listEntry struct {
	Key  string `xml:"Key"`
	Size int    `xml:"Size"`
}

type listResult struct {
	XMLName     xml.Name    `xml:"ListBucketResult"`
	IsTruncated bool        `xml:"IsTruncated"`
	Contents    []listEntry `xml:"Contents"`
}

type uploadEntry struct {
	Key       string `xml:"Key"`
	UploadID  string `xml:"UploadId"`
	Initiated string `xml:"Initiated"`
}

type uploadsResult struct {
	XMLName     xml.Name      `xml:"ListMultipartUploadsResult"`
	IsTruncated bool          `xml:"IsTruncated"`
	Uploads     []uploadEntry `xml:"Upload"`
}

// list answers the bucket-level GETs: ListObjectsV2 and ListMultipartUploads.
func (f *fakeS3) list(w http.ResponseWriter, r *http.Request, key string, q url.Values) bool {
	if r.Method != http.MethodGet || key != "" {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if q.Has("uploads") {
		out := uploadsResult{}
		for id, u := range f.uploads {
			if strings.HasPrefix(u.key, q.Get("prefix")) {
				out.Uploads = append(out.Uploads, uploadEntry{Key: u.key, UploadID: id, Initiated: u.initiated.UTC().Format("2006-01-02T15:04:05.000Z")})
			}
		}
		xmlAnswer(w, out)
		return true
	}
	limit, _ := strconv.Atoi(q.Get("max-keys"))
	if limit <= 0 {
		limit = 1000
	}
	var keys []string
	for k := range f.objects {
		if strings.HasPrefix(k, q.Get("prefix")) && k > q.Get("start-after") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := listResult{}
	if len(keys) > limit {
		keys, out.IsTruncated = keys[:limit], true
	}
	for _, k := range keys {
		out.Contents = append(out.Contents, listEntry{Key: k, Size: len(f.objects[k])})
	}
	xmlAnswer(w, out)
	return true
}

type initiateResult struct {
	XMLName  xml.Name `xml:"InitiateMultipartUploadResult"`
	Bucket   string   `xml:"Bucket"`
	Key      string   `xml:"Key"`
	UploadID string   `xml:"UploadId"`
}

type partEntry struct {
	PartNumber int    `xml:"PartNumber"`
	ETag       string `xml:"ETag"`
	Size       int    `xml:"Size"`
}

type partsResult struct {
	XMLName     xml.Name    `xml:"ListPartsResult"`
	IsTruncated bool        `xml:"IsTruncated"`
	Parts       []partEntry `xml:"Part"`
}

type completeBody struct {
	Parts []struct {
		PartNumber int    `xml:"PartNumber"`
		ETag       string `xml:"ETag"`
	} `xml:"Part"`
}

type completeResult struct {
	XMLName xml.Name `xml:"CompleteMultipartUploadResult"`
	Bucket  string   `xml:"Bucket"`
	Key     string   `xml:"Key"`
	ETag    string   `xml:"ETag"`
}

// multipart answers the multipart calls on an object, with S3's rules: an unknown upload is 404
// NoSuchUpload, a tag that does not match is 400 InvalidPart, a part under 5 MiB that is not the
// last is 400 EntityTooSmall.
func (f *fakeS3) multipart(w http.ResponseWriter, r *http.Request, key string, q url.Values) bool {
	if key == "" || (!q.Has("uploads") && !q.Has("uploadId")) {
		return false
	}
	if r.Method == http.MethodPost && q.Has("uploads") {
		f.mu.Lock()
		f.nextID++
		id := fmt.Sprintf("upload.%d_fake-id", f.nextID)
		f.uploads[id] = &fakeUpload{key: key, contentType: r.Header.Get("Content-Type"), initiated: time.Now(), parts: map[int][]byte{}}
		f.mu.Unlock()
		xmlAnswer(w, initiateResult{Bucket: f.bucket, Key: key, UploadID: id})
		return true
	}
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	id := q.Get("uploadId")
	up, ok := f.uploads[id]
	if !ok || up.key != key {
		xmlError(w, 404, "NoSuchUpload", "the upload does not exist")
		return true
	}
	switch r.Method {
	case http.MethodPut:
		n, err := strconv.Atoi(q.Get("partNumber"))
		if err != nil || n < 1 || n > 10000 {
			xmlError(w, 400, "InvalidArgument", "part number")
			return true
		}
		up.parts[n] = body
		w.Header().Set("ETag", etagOf(body))
		w.WriteHeader(200)
	case http.MethodGet:
		out := partsResult{}
		for n, p := range up.parts {
			out.Parts = append(out.Parts, partEntry{PartNumber: n, ETag: etagOf(p), Size: len(p)})
		}
		sort.Slice(out.Parts, func(i, j int) bool { return out.Parts[i].PartNumber < out.Parts[j].PartNumber })
		xmlAnswer(w, out)
	case http.MethodDelete:
		delete(f.uploads, id)
		w.WriteHeader(204)
	case http.MethodPost:
		var asked completeBody
		if err := xml.Unmarshal(body, &asked); err != nil || len(asked.Parts) == 0 {
			xmlError(w, 400, "MalformedXML", "the completion is malformed")
			return true
		}
		var whole []byte
		for i, p := range asked.Parts {
			stored, ok := up.parts[p.PartNumber]
			if !ok || strings.Trim(etagOf(stored), `"`) != strings.Trim(p.ETag, `"`) {
				xmlError(w, 400, "InvalidPart", "a part is missing or its tag does not match")
				return true
			}
			if i < len(asked.Parts)-1 && len(stored) < 5<<20 {
				xmlError(w, 400, "EntityTooSmall", "a part is under the minimum size")
				return true
			}
			whole = append(whole, stored...)
		}
		f.objects[key] = whole
		f.types[key] = up.contentType
		delete(f.uploads, id)
		xmlAnswer(w, completeResult{Bucket: f.bucket, Key: key, ETag: `"fake"`})
	default:
		w.WriteHeader(405)
	}
	return true
}
