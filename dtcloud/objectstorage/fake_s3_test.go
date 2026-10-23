package objectstorage_test

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
)

// fakeS3 is a path-style S3 service with what the bucket resources use. The
// configuration documents a request sends are stored as sent and returned as
// they are, which is what the real service does for the ones read back.
type fakeS3 struct {
	mu      sync.Mutex
	buckets map[string]*fakeBucket
	// taken are names that belong to another account.
	taken map[string]bool

	// keys are the access keys the storage accepts, with their secrets. The
	// provider's own key is one of them; the CMS endpoints add and remove more.
	keys map[string]string
	// pending counts the requests a new key is still refused for, as the real
	// storage does for a moment after a key is created.
	pending map[string]int
	// keyDelay is what pending starts at for a key created through the CMS.
	keyDelay int
	// services are the S3 services the account has bought.
	services map[int]bool
	// serviceKeys are each service's keys, oldest first; at most two, and a
	// create past that answers with the newest one, as the platform does.
	serviceKeys map[int][]string
	created     int
}

type fakeBucket struct {
	versioning string
	lifecycle  []byte
	cors       []byte
	policy     []byte
	// objects maps a key to its version ids, oldest first. A delete marker is a
	// version id starting with "marker".
	objects map[string][]string
	nextID  int
	// cleared are the settings deleted at least once: the real service then
	// answers a read of them with a bare NotFound instead of the S3 code.
	cleared map[string]bool
}

func newFakeS3() *fakeS3 {
	return &fakeS3{
		buckets:  map[string]*fakeBucket{},
		taken:    map[string]bool{},
		keys:     map[string]string{"test-s3-access-key": "test-s3-secret-key"},
		pending:  map[string]int{},
		services: map[int]bool{5450: true},
		// The provider's own key is one of its service's two.
		serviceKeys: map[int][]string{5450: {"test-s3-access-key"}},
	}
}

// accessKeyOf returns the access key id a signed request names.
func accessKeyOf(r *http.Request) string {
	_, rest, _ := strings.Cut(r.Header.Get("Authorization"), "Credential=")
	id, _, _ := strings.Cut(rest, "/")
	return id
}

// serveS3Keys is the CMS's key endpoints. The listing names one key per
// account, as the real one does, however many there are.
func (f *fakeS3) serveS3Keys(w http.ResponseWriter, r *http.Request) {
	if !acctest.RequireAuth(w, r) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	fail := func(status int, message string) {
		acctest.WriteJSON(w, status, map[string]any{"errorMessage": message})
	}
	serviceID, _ := strconv.Atoi(r.URL.Query().Get("serviceId"))
	if r.Method == http.MethodPost {
		var body struct {
			ServiceID int `json:"serviceId"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		serviceID = body.ServiceID
	}
	if !f.services[serviceID] {
		fail(http.StatusInternalServerError, fmt.Sprintf("No server found for serviceId: %d", serviceID))
		return
	}

	switch {
	case r.Method == http.MethodGet:
		acctest.WriteJSON(w, http.StatusOK, map[string]any{
			"result": "success", "message": "",
			"data": map[string]any{
				"server":    map[string]any{"settings": map[string]any{"apiEndpoint": "http://" + r.Host + "/"}},
				"s3User":    []map[string]any{{"id": "test-s3-access-key"}},
				"keysCount": 1,
			},
		})
	case r.Method == http.MethodPost:
		if keys := f.serviceKeys[serviceID]; len(keys) >= 2 {
			id := keys[len(keys)-1]
			acctest.WriteJSON(w, http.StatusOK, map[string]any{
				"result": "success", "message": "",
				"data": map[string]any{"keyId": id, "secretKey": f.keys[id], "keysCount": 1},
			})
			return
		}
		f.created++
		id, secret := fmt.Sprintf("FAKEKEY%04d", f.created), fmt.Sprintf("fake-secret-%d", f.created)
		f.keys[id] = secret
		f.pending[id] = f.keyDelay
		f.serviceKeys[serviceID] = append(f.serviceKeys[serviceID], id)
		acctest.WriteJSON(w, http.StatusOK, map[string]any{
			"result": "success", "message": "",
			"data": map[string]any{"keyId": id, "secretKey": secret, "keysCount": 1},
		})
	case r.Method == http.MethodDelete:
		id := strings.TrimPrefix(r.URL.Path, "/cms/client/s3-keys/")
		if _, ok := f.keys[id]; !ok {
			fail(http.StatusInternalServerError, "Wrong response from API. HTTP Error code 404. Check logs.")
			return
		}
		delete(f.keys, id)
		kept := f.serviceKeys[serviceID][:0]
		for _, k := range f.serviceKeys[serviceID] {
			if k != id {
				kept = append(kept, k)
			}
		}
		f.serviceKeys[serviceID] = kept
		acctest.WriteJSON(w, http.StatusOK, map[string]any{"result": "success", "message": "", "data": 1})
	default:
		fail(http.StatusMethodNotAllowed, "method not allowed")
	}
}

// seed stores versions of a key, as uploads outside Terraform would.
func (f *fakeS3) seed(bucket, key string, versions int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.buckets[bucket]
	for i := 0; i < versions; i++ {
		b.nextID++
		b.objects[key] = append(b.objects[key], fmt.Sprintf("v%d", b.nextID))
	}
}

func (f *fakeS3) bucket(name string) (*fakeBucket, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.buckets[name]
	return b, ok
}

func s3Error(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message></Error>`, code, code)
}

func writeXML(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?>`+body)
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The provider's own API calls share the server; only the S3 key endpoints
	// answer.
	if strings.HasPrefix(r.URL.Path, "/cms/client/s3-keys") {
		f.serveS3Keys(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/openstack") || strings.HasPrefix(r.URL.Path, "/cms") {
		acctest.NotFound(w, "no such route")
		return
	}
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") {
		s3Error(w, http.StatusForbidden, "AccessDenied")
		return
	}
	f.mu.Lock()
	id := accessKeyOf(r)
	_, known := f.keys[id]
	if known && f.pending[id] > 0 {
		f.pending[id]--
		known = false
	}
	f.mu.Unlock()
	if !known {
		s3Error(w, http.StatusForbidden, "InvalidAccessKeyId")
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/")
	name, key, _ := strings.Cut(path, "/")
	q := r.URL.Query()
	// The SDK names some operations in the query; it carries no meaning here.
	q.Del("x-id")
	body, _ := io.ReadAll(r.Body)

	f.mu.Lock()
	defer f.mu.Unlock()

	if name == "" {
		var sb strings.Builder
		names := make([]string, 0, len(f.buckets))
		for n := range f.buckets {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Fprintf(&sb, "<Bucket><Name>%s</Name></Bucket>", n)
		}
		writeXML(w, "<ListAllMyBucketsResult><Buckets>"+sb.String()+"</Buckets></ListAllMyBucketsResult>")
		return
	}

	b, exists := f.buckets[name]
	if r.Method == http.MethodPut && key == "" && len(q) == 0 {
		switch {
		case exists:
			s3Error(w, http.StatusConflict, "BucketAlreadyOwnedByYou")
		case f.taken[name]:
			s3Error(w, http.StatusConflict, "BucketAlreadyExists")
		default:
			f.buckets[name] = &fakeBucket{objects: map[string][]string{}, cleared: map[string]bool{}}
			w.WriteHeader(http.StatusOK)
		}
		return
	}
	if !exists {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		s3Error(w, http.StatusNotFound, "NoSuchBucket")
		return
	}

	if key != "" {
		// Only deletes of a version are needed: uploads are seeded.
		if r.Method != http.MethodDelete {
			s3Error(w, http.StatusNotImplemented, "NotImplemented")
			return
		}
		version := q.Get("versionId")
		kept := b.objects[key][:0]
		for _, v := range b.objects[key] {
			if v != version {
				kept = append(kept, v)
			}
		}
		if version == "" {
			// A versioned bucket only gains a delete marker.
			b.nextID++
			kept = append(kept, fmt.Sprintf("marker%d", b.nextID))
		}
		if len(kept) == 0 {
			delete(b.objects, key)
		} else {
			b.objects[key] = kept
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	switch {
	case q.Has("versioning"):
		switch r.Method {
		case http.MethodPut:
			var doc struct {
				Status string `xml:"Status"`
			}
			if err := xml.Unmarshal(body, &doc); err != nil {
				s3Error(w, http.StatusBadRequest, "MalformedXML")
				return
			}
			b.versioning = doc.Status
			w.WriteHeader(http.StatusOK)
		default:
			status := ""
			if b.versioning != "" {
				status = "<Status>" + b.versioning + "</Status>"
			}
			writeXML(w, "<VersioningConfiguration>"+status+"</VersioningConfiguration>")
		}
	case q.Has("lifecycle"):
		f.document(w, r, b, "lifecycle", &b.lifecycle, body, "NoSuchLifecycleConfiguration")
	case q.Has("cors"):
		f.document(w, r, b, "cors", &b.cors, body, "NoSuchCORSConfiguration")
	case q.Has("policy"):
		f.document(w, r, b, "policy", &b.policy, body, "NoSuchBucketPolicy")
	case q.Has("versions"):
		var sb strings.Builder
		keys := make([]string, 0, len(b.objects))
		for k := range b.objects {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, v := range b.objects[k] {
				tag := "Version"
				if strings.HasPrefix(v, "marker") {
					tag = "DeleteMarker"
				}
				fmt.Fprintf(&sb, "<%s><Key>%s</Key><VersionId>%s</VersionId></%s>", tag, k, v, tag)
			}
		}
		writeXML(w, "<ListVersionsResult><Name>"+name+"</Name><IsTruncated>false</IsTruncated>"+sb.String()+"</ListVersionsResult>")
	case r.Method == http.MethodHead:
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodDelete:
		if len(b.objects) > 0 {
			s3Error(w, http.StatusConflict, "BucketNotEmpty")
			return
		}
		delete(f.buckets, name)
		w.WriteHeader(http.StatusNoContent)
	default:
		s3Error(w, http.StatusNotImplemented, "NotImplemented")
	}
}

// document serves a sub-resource stored as one document.
func (f *fakeS3) document(w http.ResponseWriter, r *http.Request, b *fakeBucket, setting string, stored *[]byte, body []byte, missing string) {
	switch r.Method {
	case http.MethodPut:
		*stored = body
		w.WriteHeader(http.StatusOK)
	case http.MethodDelete:
		*stored = nil
		b.cleared[setting] = true
		w.WriteHeader(http.StatusNoContent)
	default:
		if *stored == nil {
			if b.cleared[setting] {
				s3Error(w, http.StatusNotFound, "NotFound")
				return
			}
			s3Error(w, http.StatusNotFound, missing)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusOK)
		w.Write(*stored)
	}
}

// s3ProviderConfig points both the API and object storage at the fake.
func s3ProviderConfig(endpoint string) string {
	return fmt.Sprintf(`
provider "dtcloud" {
  access_key   = "test-access-key"
  secret_key   = "test-secret-key"
  api_endpoint = %[1]q
  region_id    = "1"

  s3 {
    endpoint   = %[1]q
    access_key = "test-s3-access-key"
    secret_key = "test-s3-secret-key"
  }
}
`, endpoint)
}
