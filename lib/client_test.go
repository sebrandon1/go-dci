package lib

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func newTestClient(serverURL string) *Client {
	return &Client{BaseURL: serverURL, AccessKey: "testKey", SecretKey: "testSecret", httpClient: &http.Client{}, MaxRetries: 1}
}

func TestResourceURL(t *testing.T) {
	assert.Equal(t, "https://api.example.com/topics/abc-123", resourceURL("https://api.example.com", "topics", "abc-123"))
	assert.Equal(t, "https://api.example.com/jobs/id%2Fwith%2Fslashes", resourceURL("https://api.example.com", "jobs", "id/with/slashes"))
	assert.Equal(t, "https://api.example.com/users/id%20with%20spaces", resourceURL("https://api.example.com", "users", "id with spaces"))
}

func TestResourceSubURL(t *testing.T) {
	assert.Equal(t, "https://api.example.com/topics/abc-123/components", resourceSubURL("https://api.example.com", "topics", "abc-123", "components"))
	assert.Equal(t, "https://api.example.com/jobs/id%2Funsafe/files", resourceSubURL("https://api.example.com", "jobs", "id/unsafe", "files"))
}

func TestNewClient(t *testing.T) {
	client := NewClient("testAccessKey", "testSecretKey")

	assert.NotNil(t, client)
	assert.Equal(t, "testAccessKey", client.AccessKey)
	assert.Equal(t, "testSecretKey", client.SecretKey)
	assert.Equal(t, DCIURL, client.BaseURL)
	assert.NotNil(t, client.httpClient)
	assert.Equal(t, 3, client.MaxRetries)
	assert.Equal(t, 30*time.Second, client.RequestTimeout)
	assert.Equal(t, 5*time.Second, client.TLSTimeout)
	assert.Equal(t, 10*time.Second, client.DialTimeout)
}

func TestNewClient_HTTPClientTimeouts(t *testing.T) {
	client := NewClient("testAccessKey", "testSecretKey")

	// Verify HTTP client has timeout configured
	assert.Equal(t, 30*time.Second, client.httpClient.Timeout)

	// Verify transport timeouts are configured
	transport, ok := client.httpClient.Transport.(*http.Transport)
	assert.True(t, ok, "Transport should be *http.Transport")
	assert.Equal(t, 5*time.Second, transport.TLSHandshakeTimeout)
	assert.Equal(t, 30*time.Second, transport.ResponseHeaderTimeout)
}

func TestGetComponents_EmptyResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/components")

		response := ComponentsResponse{
			Meta:       Meta{Count: 0},
			Components: []Components{},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	components, err := client.GetComponents(context.Background())
	assert.NoError(t, err)
	assert.NotNil(t, components)
	assert.Len(t, components, 1)
	assert.Empty(t, components[0].Components)
}

func TestGetComponents_WithData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := ComponentsResponse{
			Meta: Meta{Count: 2},
			Components: []Components{
				{
					ID:      "comp-1",
					Name:    "OpenShift 4.14",
					Type:    "ocp",
					Version: "4.14.1",
					TopicID: "topic-123",
				},
				{
					ID:      "comp-2",
					Name:    "certsuite v1.0.0",
					Type:    "certsuite",
					Version: "v1.0.0",
					TopicID: "topic-123",
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	components, err := client.GetComponents(context.Background())
	assert.NoError(t, err)
	assert.NotNil(t, components)
	assert.Len(t, components, 1)
	assert.Len(t, components[0].Components, 2)
	assert.Equal(t, "comp-1", components[0].Components[0].ID)
	assert.Equal(t, "OpenShift 4.14", components[0].Components[0].Name)
}

func TestGetComponentsByTopicID(t *testing.T) {
	expectedTopicID := "topic-456"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		whereParam := r.URL.Query().Get("where")
		assert.Contains(t, whereParam, "topic_id:"+expectedTopicID)

		response := ComponentsResponse{
			Meta: Meta{Count: 1},
			Components: []Components{
				{
					ID:      "comp-filtered",
					Name:    "Filtered Component",
					Type:    "test",
					Version: "1.0.0",
					TopicID: expectedTopicID,
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	components, err := client.GetComponentsByTopicID(context.Background(), expectedTopicID)
	assert.NoError(t, err)
	assert.NotNil(t, components)
	assert.Len(t, components, 1)
	assert.Len(t, components[0].Components, 1)
	assert.Equal(t, expectedTopicID, components[0].Components[0].TopicID)
}

func TestGetComponentsFilteredWhereClause(t *testing.T) {
	tests := []struct {
		name          string
		topicID       string
		componentType string
		nameFilter    string
		wantWhere     []string
	}{
		{name: "no filters", wantWhere: nil},
		{name: "one filter", topicID: "topic-1", wantWhere: []string{"topic_id:topic-1"}},
		{
			name:          "all filters",
			topicID:       "topic-1",
			componentType: "ocp",
			nameFilter:    "4.17",
			wantWhere:     []string{"topic_id:topic-1,type:ocp"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var query map[string][]string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query = r.URL.Query()
				_ = json.NewEncoder(w).Encode(ComponentsResponse{Meta: Meta{Count: 0}})
			}))
			defer server.Close()

			client := newTestClient(server.URL)
			_, err := client.GetComponentsFiltered(context.Background(), tt.topicID, tt.componentType, tt.nameFilter, 1)
			assert.NoError(t, err)
			assert.Equal(t, tt.wantWhere, query["where"])
		})
	}
}

func TestFetchComponents_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	components, err := client.fetchComponents(context.Background(), "", "", "", 100, 0)
	assert.Error(t, err)
	assert.Empty(t, components.Components)
}

func TestFetchComponents_InvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte("invalid json"))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	components, err := client.fetchComponents(context.Background(), "", "", "", 100, 0)
	assert.Error(t, err)
	assert.Empty(t, components.Components)
}

func TestComponentsResponse_Struct(t *testing.T) {
	original := ComponentsResponse{
		Meta: Meta{Count: 1},
		Components: []Components{
			{
				ID:                   "test-id",
				Name:                 "Test Component",
				Type:                 "test-type",
				Version:              "1.0.0",
				TopicID:              "topic-id",
				CanonicalProjectName: "test-project",
				DisplayName:          "Test Display Name",
				State:                "active",
			},
		},
	}

	jsonBytes, err := json.Marshal(original)
	assert.NoError(t, err)

	var decoded ComponentsResponse
	err = json.Unmarshal(jsonBytes, &decoded)
	assert.NoError(t, err)

	assert.Equal(t, original.Meta.Count, decoded.Meta.Count)
	assert.Len(t, decoded.Components, 1)
	assert.Equal(t, original.Components[0].ID, decoded.Components[0].ID)
	assert.Equal(t, original.Components[0].Name, decoded.Components[0].Name)
	assert.Equal(t, original.Components[0].Type, decoded.Components[0].Type)
}

func TestGetIdentity_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/identity", r.URL.Path)
		assert.Equal(t, "GET", r.Method)

		response := IdentityResponse{
			Identity: Identity{
				ID:       "remoteci-123",
				Name:     "test-remoteci",
				Type:     "remoteci",
				TeamID:   "team-456",
				TeamName: "Test Team",
				State:    "active",
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	identity, err := client.GetIdentity(context.Background())
	assert.NoError(t, err)
	assert.NotNil(t, identity)
	assert.Equal(t, "remoteci-123", identity.Identity.ID)
	assert.Equal(t, "test-remoteci", identity.Identity.Name)
	assert.Equal(t, "remoteci", identity.Identity.Type)
	assert.Equal(t, "team-456", identity.Identity.TeamID)
	assert.Equal(t, "Test Team", identity.Identity.TeamName)
	assert.Equal(t, "active", identity.Identity.State)
}

func TestGetIdentity_UserType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := IdentityResponse{
			Identity: Identity{
				ID:       "user-789",
				Name:     "testuser",
				Type:     "user",
				Email:    "testuser@example.com",
				Fullname: "Test User",
				TeamID:   "team-456",
				TeamName: "Test Team",
				State:    "active",
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	identity, err := client.GetIdentity(context.Background())
	assert.NoError(t, err)
	assert.NotNil(t, identity)
	assert.Equal(t, "user", identity.Identity.Type)
	assert.Equal(t, "testuser@example.com", identity.Identity.Email)
	assert.Equal(t, "Test User", identity.Identity.Fullname)
}

func TestGetIdentity_AuthenticationFailed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	client := &Client{
		BaseURL:    server.URL,
		AccessKey:  "badKey",
		SecretKey:  "badSecret",
		httpClient: &http.Client{},
		MaxRetries: 1,
	}

	identity, err := client.GetIdentity(context.Background())
	assert.Error(t, err)
	assert.Nil(t, identity)
	assert.Contains(t, err.Error(), "Authentication failed")
}

func TestGetIdentity_InvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte("invalid json"))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	identity, err := client.GetIdentity(context.Background())
	assert.Error(t, err)
	assert.Nil(t, identity)
}

func TestIdentityResponse_Struct(t *testing.T) {
	original := IdentityResponse{
		Identity: Identity{
			ID:        "test-id",
			Name:      "test-name",
			Type:      "remoteci",
			Email:     "test@example.com",
			Etag:      "etag-123",
			Fullname:  "Test Fullname",
			State:     "active",
			TeamID:    "team-id",
			TeamName:  "Team Name",
			Timezone:  "UTC",
			CreatedAt: "2024-01-01T00:00:00.000000",
			UpdatedAt: "2024-01-02T00:00:00.000000",
		},
	}

	jsonBytes, err := json.Marshal(original)
	assert.NoError(t, err)

	var decoded IdentityResponse
	err = json.Unmarshal(jsonBytes, &decoded)
	assert.NoError(t, err)

	assert.Equal(t, original.Identity.ID, decoded.Identity.ID)
	assert.Equal(t, original.Identity.Name, decoded.Identity.Name)
	assert.Equal(t, original.Identity.Type, decoded.Identity.Type)
	assert.Equal(t, original.Identity.Email, decoded.Identity.Email)
	assert.Equal(t, original.Identity.TeamName, decoded.Identity.TeamName)
}

func TestGetComponentTypes_EmptyResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/componenttypes")

		response := ComponentTypesResponse{
			Meta:           Meta{Count: 0},
			ComponentTypes: []ComponentType{},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	componentTypes, err := client.GetComponentTypes(context.Background())
	assert.NoError(t, err)
	assert.NotNil(t, componentTypes)
	assert.Len(t, componentTypes, 1)
	assert.Empty(t, componentTypes[0].ComponentTypes)
}

func TestGetComponentTypes_WithData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/componenttypes", r.URL.Path)
		assert.Equal(t, "GET", r.Method)

		response := ComponentTypesResponse{
			Meta: Meta{Count: 3},
			ComponentTypes: []ComponentType{
				{
					ID:    "ct-1",
					Name:  "ocp",
					State: "active",
				},
				{
					ID:    "ct-2",
					Name:  "certsuite",
					State: "active",
				},
				{
					ID:    "ct-3",
					Name:  "rhel",
					State: "active",
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	componentTypes, err := client.GetComponentTypes(context.Background())
	assert.NoError(t, err)
	assert.NotNil(t, componentTypes)
	assert.Len(t, componentTypes, 1)
	assert.Len(t, componentTypes[0].ComponentTypes, 3)
	assert.Equal(t, "ct-1", componentTypes[0].ComponentTypes[0].ID)
	assert.Equal(t, "ocp", componentTypes[0].ComponentTypes[0].Name)
	assert.Equal(t, "certsuite", componentTypes[0].ComponentTypes[1].Name)
}

func TestFetchComponentTypes_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	componentTypes, err := client.fetchComponentTypes(context.Background(), "", 100, 0)
	assert.Error(t, err)
	assert.Empty(t, componentTypes.ComponentTypes)
}

func TestFetchComponentTypes_InvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte("invalid json"))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	componentTypes, err := client.fetchComponentTypes(context.Background(), "", 100, 0)
	assert.Error(t, err)
	assert.Empty(t, componentTypes.ComponentTypes)
}

func TestComponentTypesResponse_Struct(t *testing.T) {
	original := ComponentTypesResponse{
		Meta: Meta{Count: 2},
		ComponentTypes: []ComponentType{
			{
				ID:        "ct-1",
				Name:      "ocp",
				Etag:      "etag-123",
				State:     "active",
				CreatedAt: "2024-01-01T00:00:00.000000",
				UpdatedAt: "2024-01-02T00:00:00.000000",
			},
			{
				ID:    "ct-2",
				Name:  "certsuite",
				State: "active",
			},
		},
	}

	jsonBytes, err := json.Marshal(original)
	assert.NoError(t, err)

	var decoded ComponentTypesResponse
	err = json.Unmarshal(jsonBytes, &decoded)
	assert.NoError(t, err)

	assert.Equal(t, original.Meta.Count, decoded.Meta.Count)
	assert.Len(t, decoded.ComponentTypes, 2)
	assert.Equal(t, original.ComponentTypes[0].ID, decoded.ComponentTypes[0].ID)
	assert.Equal(t, original.ComponentTypes[0].Name, decoded.ComponentTypes[0].Name)
	assert.Equal(t, original.ComponentTypes[1].Name, decoded.ComponentTypes[1].Name)
}

func TestCreateJob_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/jobs", r.URL.Path)
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		// Verify request body
		var reqBody CreateJobRequest
		err := json.NewDecoder(r.Body).Decode(&reqBody)
		assert.NoError(t, err)
		assert.Equal(t, "topic-123", reqBody.TopicID)

		response := CreateJobResponse{
			Job: Job{
				ID:        "job-456",
				TopicID:   "topic-123",
				Status:    "new",
				State:     "active",
				CreatedAt: "2024-01-01T00:00:00.000000",
			},
		}
		w.WriteHeader(http.StatusCreated)
		w.Header().Set("Content-Type", "application/json")
		err = json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	response, err := client.CreateJob(context.Background(), "topic-123", []string{"comp-1", "comp-2"}, "test comment")
	assert.NoError(t, err)
	assert.NotNil(t, response)
	assert.Equal(t, "job-456", response.Job.ID)
	assert.Equal(t, "topic-123", response.Job.TopicID)
	assert.Equal(t, "new", response.Job.Status)
}

func TestCreateJob_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, err := w.Write([]byte(`{"error": "invalid topic_id"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	response, err := client.CreateJob(context.Background(), "invalid-topic", nil, "")
	assert.Error(t, err)
	assert.Nil(t, response)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestUpdateJobState_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/jobstates", r.URL.Path)
		assert.Equal(t, "POST", r.Method)

		var reqBody UpdateJobStateRequest
		err := json.NewDecoder(r.Body).Decode(&reqBody)
		assert.NoError(t, err)
		assert.Equal(t, "job-123", reqBody.JobID)
		assert.Equal(t, "running", reqBody.Status)

		response := JobStateResponse{}
		response.JobState.ID = "jobstate-789"
		response.JobState.JobID = "job-123"
		response.JobState.Status = "running"
		response.JobState.CreatedAt = "2024-01-01T00:00:00.000000"

		w.WriteHeader(http.StatusCreated)
		w.Header().Set("Content-Type", "application/json")
		err = json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	response, err := client.UpdateJobState(context.Background(), "job-123", JobStateRunning, "starting test run")
	assert.NoError(t, err)
	assert.NotNil(t, response)
	assert.Equal(t, "jobstate-789", response.JobState.ID)
	assert.Equal(t, "job-123", response.JobState.JobID)
	assert.Equal(t, "running", response.JobState.Status)
}

func TestUpdateJobState_ToSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody UpdateJobStateRequest
		err := json.NewDecoder(r.Body).Decode(&reqBody)
		assert.NoError(t, err)
		assert.Equal(t, "success", reqBody.Status)

		response := JobStateResponse{}
		response.JobState.ID = "jobstate-101"
		response.JobState.JobID = reqBody.JobID
		response.JobState.Status = "success"

		w.WriteHeader(http.StatusCreated)
		err = json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	response, err := client.UpdateJobState(context.Background(), "job-123", JobStateSuccess, "")
	assert.NoError(t, err)
	assert.Equal(t, "success", response.JobState.Status)
}

func TestUpdateJobState_ToFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody UpdateJobStateRequest
		err := json.NewDecoder(r.Body).Decode(&reqBody)
		assert.NoError(t, err)
		assert.Equal(t, "failure", reqBody.Status)

		response := JobStateResponse{}
		response.JobState.ID = "jobstate-102"
		response.JobState.JobID = reqBody.JobID
		response.JobState.Status = "failure"
		response.JobState.Comment = reqBody.Comment

		w.WriteHeader(http.StatusCreated)
		err = json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	response, err := client.UpdateJobState(context.Background(), "job-123", JobStateFailure, "tests failed")
	assert.NoError(t, err)
	assert.Equal(t, "failure", response.JobState.Status)
}

func TestUpdateJobState_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "job not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	response, err := client.UpdateJobState(context.Background(), "nonexistent-job", JobStateRunning, "")
	assert.Error(t, err)
	assert.Nil(t, response)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestUploadFileContent_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/files", r.URL.Path)
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "job-123", r.Header.Get("DCI-JOB-ID"))
		assert.Equal(t, "test-results.xml", r.Header.Get("DCI-NAME"))
		assert.Equal(t, "application/junit", r.Header.Get("DCI-MIME"))

		response := UploadFileResponse{}
		response.File.ID = "file-456"
		response.File.JobID = "job-123"
		response.File.Name = "test-results.xml"
		response.File.Mime = "application/junit"
		response.File.Size = "1024"
		response.File.CreatedAt = "2024-01-01T00:00:00.000000"

		w.WriteHeader(http.StatusCreated)
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	content := []byte("<testsuites><testsuite></testsuite></testsuites>")
	response, err := client.UploadFileContent(context.Background(), "job-123", "test-results.xml", "application/junit", content)
	assert.NoError(t, err)
	assert.NotNil(t, response)
	assert.Equal(t, "file-456", response.File.ID)
	assert.Equal(t, "job-123", response.File.JobID)
	assert.Equal(t, "test-results.xml", response.File.Name)
	assert.Equal(t, "application/junit", response.File.Mime)
}

func TestUploadFileContent_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, err := w.Write([]byte(`{"error": "invalid job_id"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	response, err := client.UploadFileContent(context.Background(), "invalid-job", "test.xml", "application/junit", []byte("content"))
	assert.Error(t, err)
	assert.Nil(t, response)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestCreateJobRequest_Struct(t *testing.T) {
	original := CreateJobRequest{
		TopicID:    "topic-123",
		Components: []string{"comp-1", "comp-2"},
		Comment:    "test comment",
	}

	jsonBytes, err := json.Marshal(original)
	assert.NoError(t, err)

	var decoded CreateJobRequest
	err = json.Unmarshal(jsonBytes, &decoded)
	assert.NoError(t, err)

	assert.Equal(t, original.TopicID, decoded.TopicID)
	assert.Equal(t, original.Components, decoded.Components)
	assert.Equal(t, original.Comment, decoded.Comment)
}

func TestJobStateConstants(t *testing.T) {
	assert.Equal(t, JobState("new"), JobStateNew)
	assert.Equal(t, JobState("pre-run"), JobStatePreRun)
	assert.Equal(t, JobState("running"), JobStateRunning)
	assert.Equal(t, JobState("post-run"), JobStatePostRun)
	assert.Equal(t, JobState("success"), JobStateSuccess)
	assert.Equal(t, JobState("failure"), JobStateFailure)
	assert.Equal(t, JobState("killed"), JobStateKilled)
	assert.Equal(t, JobState("error"), JobStateError)
}

func TestGetTopics_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/topics")
		assert.Equal(t, "GET", r.Method)

		response := TopicsResponse{
			Meta: Meta{Count: 1},
			Topics: []Topic{
				{
					ID:        "topic-1",
					Name:      "OCP-4.14",
					ProductID: "prod-1",
					State:     "active",
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	topics, err := client.GetTopics(context.Background())
	assert.NoError(t, err)
	assert.NotNil(t, topics)
	assert.Len(t, topics, 1)
	assert.Len(t, topics[0].Topics, 1)
	assert.Equal(t, "topic-1", topics[0].Topics[0].ID)
	assert.Equal(t, "OCP-4.14", topics[0].Topics[0].Name)
}

func TestGetTopics_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	topics, err := client.GetTopics(context.Background())
	assert.Error(t, err)
	assert.Nil(t, topics)
}

func TestGetTopic_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/topics/topic-123")
		assert.Equal(t, "GET", r.Method)

		response := TopicResponse{Topic: Topic{ID: "topic-123", Name: "OCP-4.14", ProductID: "prod-1"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetTopic(context.Background(), "topic-123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "topic-123", result.Topic.ID)
	assert.Equal(t, "OCP-4.14", result.Topic.Name)
}

func TestGetTopic_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetTopic(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestCreateTopic_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		var reqBody CreateTopicRequest
		err := json.NewDecoder(r.Body).Decode(&reqBody)
		assert.NoError(t, err)
		assert.Equal(t, "OCP-4.15", reqBody.Name)
		assert.Equal(t, "prod-1", reqBody.ProductID)
		assert.Equal(t, []string{"ocp", "certsuite"}, reqBody.ComponentTypes)

		response := TopicResponse{Topic: Topic{ID: "new-topic", Name: "OCP-4.15", ProductID: "prod-1"}}
		w.WriteHeader(http.StatusCreated)
		w.Header().Set("Content-Type", "application/json")
		err = json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.CreateTopic(context.Background(), "OCP-4.15", "prod-1", []string{"ocp", "certsuite"})
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "new-topic", result.Topic.ID)
}

func TestCreateTopic_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, err := w.Write([]byte(`{"error": "invalid"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.CreateTopic(context.Background(), "bad", "bad", nil)
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestUpdateTopic_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "PUT", r.Method)
		assert.Contains(t, r.URL.Path, "/topics/topic-123")

		response := TopicResponse{Topic: Topic{ID: "topic-123", Name: "updated-topic"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateTopic(context.Background(), "topic-123", UpdateTopicRequest{Name: "updated-topic"})
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "updated-topic", result.Topic.Name)
}

func TestUpdateTopic_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateTopic(context.Background(), "nonexistent", UpdateTopicRequest{Name: "x"})
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestDeleteTopic_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "DELETE", r.Method)
		assert.Contains(t, r.URL.Path, "/topics/topic-123")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteTopic(context.Background(), "topic-123")
	assert.NoError(t, err)
}

func TestDeleteTopic_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteTopic(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetTopicComponents_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/topics/topic-123/components")
		assert.Equal(t, "GET", r.Method)

		response := ComponentsResponse{
			Meta: Meta{Count: 1},
			Components: []Components{
				{ID: "comp-1", Name: "OCP 4.14", TopicID: "topic-123"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetTopicComponents(context.Background(), "topic-123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Len(t, result, 1)
	assert.Len(t, result[0].Components, 1)
	assert.Equal(t, "comp-1", result[0].Components[0].ID)
}

func TestGetTopicComponents_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetTopicComponents(context.Background(), "topic-123")
	assert.Error(t, err)
	assert.Nil(t, result)
}

func TestFetchTopics_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := TopicsResponse{
			Meta: Meta{Count: 1},
			Topics: []Topic{
				{ID: "topic-1", Name: "test"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.fetchTopics(context.Background(), "", 100, 0)
	assert.NoError(t, err)
	assert.Len(t, result.Topics, 1)
	assert.Equal(t, "topic-1", result.Topics[0].ID)
}

func TestFetchTopics_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.fetchTopics(context.Background(), "", 100, 0)
	assert.Error(t, err)
	assert.Empty(t, result.Topics)
}

func TestFetchTopics_InvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte("invalid json"))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.fetchTopics(context.Background(), "", 100, 0)
	assert.Error(t, err)
	assert.Empty(t, result.Topics)
}

func TestFetchTopicComponents_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := ComponentsResponse{
			Meta:       Meta{Count: 1},
			Components: []Components{{ID: "comp-1", Name: "test-comp"}},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.fetchTopicComponents(context.Background(), "topic-123", 100, 0)
	assert.NoError(t, err)
	assert.Len(t, result.Components, 1)
	assert.Equal(t, "comp-1", result.Components[0].ID)
}

func TestFetchTopicComponents_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.fetchTopicComponents(context.Background(), "topic-123", 100, 0)
	assert.Error(t, err)
	assert.Empty(t, result.Components)
}

func TestFetchTopicComponents_InvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte("invalid json"))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.fetchTopicComponents(context.Background(), "topic-123", 100, 0)
	assert.Error(t, err)
	assert.Empty(t, result.Components)
}

func TestGetJobs_Success(t *testing.T) {
	recentTimestamp := time.Now().Format("2006-01-02T15:04:05.999999")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/jobs")

		response := JobsResponse{
			Meta: Meta{Count: 1},
			Jobs: []Job{
				{
					ID:        "job-1",
					CreatedAt: recentTimestamp,
					Status:    "success",
					State:     "active",
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	jobs, err := client.GetJobs(context.Background(), 7)
	assert.NoError(t, err)
	assert.NotNil(t, jobs)
	assert.Len(t, jobs, 1)
	assert.Len(t, jobs[0].Jobs, 1)
	assert.Equal(t, "job-1", jobs[0].Jobs[0].ID)
}

func TestGetJobs_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	jobs, err := client.GetJobs(context.Background(), 7)
	assert.Error(t, err)
	assert.Nil(t, jobs)
}

func TestGetJobsFilteredQuery(t *testing.T) {
	var where, query string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		where = r.URL.Query().Get("where")
		query = r.URL.Query().Get("query")
		_ = json.NewEncoder(w).Encode(JobsResponse{Jobs: []Job{{ID: "job-1", Status: "failure"}}})
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	filter := JobFilter{Status: "failure", TopicID: "topic-1", Name: "nightly", RemoteciID: "rci-1"}
	responses, err := client.GetJobsFiltered(context.Background(), filter, 5)

	assert.NoError(t, err)
	assert.Len(t, responses, 1)
	assert.Equal(t, "status:failure,topic_id:topic-1,remoteci_id:rci-1", where)
	assert.Equal(t, "ilike(name,%nightly%)", query)
}

func TestGetJobsFilteredByAgeTrimsOldMatches(t *testing.T) {
	old := time.Now().Add(-30 * 24 * time.Hour).Format(dateFormat)
	recent := time.Now().Add(-time.Hour).Format(dateFormat)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(JobsResponse{Jobs: []Job{
			{ID: "old", CreatedAt: old},
			{ID: "new", CreatedAt: recent},
		}})
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	responses, err := client.GetJobsFilteredByAge(context.Background(), JobFilter{Name: "nightly"}, 7)
	assert.NoError(t, err)

	var ids []string
	for _, page := range responses {
		for _, job := range page.Jobs {
			ids = append(ids, job.ID)
		}
	}
	assert.Equal(t, []string{"new"}, ids)
}

func TestGetJobsByDate_Success(t *testing.T) {
	// Use UTC because time.Parse with dateFormat produces UTC times
	now := time.Now().UTC()
	jobCreatedAt := now.Format("2006-01-02T15:04:05.999999")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := JobsResponse{
			Meta: Meta{Count: 1},
			Jobs: []Job{
				{
					ID:        "job-date-1",
					CreatedAt: jobCreatedAt,
					Status:    "success",
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	jobs, err := client.GetJobsByDate(context.Background(), now.Add(-time.Hour), now.Add(time.Hour))
	assert.NoError(t, err)
	assert.NotNil(t, jobs)
	assert.Len(t, jobs, 1)
	assert.Equal(t, "job-date-1", jobs[0].Jobs[0].ID)
}

func TestGetJobsByDate_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	jobs, err := client.GetJobsByDate(context.Background(), time.Now(), time.Now().Add(time.Hour))
	assert.Error(t, err)
	assert.Nil(t, jobs)
}

func TestGetJob_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/jobs/job-123")
		assert.Equal(t, "GET", r.Method)

		response := JobResponse{Job: Job{ID: "job-123", Status: "success", State: "active"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetJob(context.Background(), "job-123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "job-123", result.Job.ID)
	assert.Equal(t, "success", result.Job.Status)
}

func TestGetJob_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetJob(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestUpdateJob_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "PUT", r.Method)
		assert.Contains(t, r.URL.Path, "/jobs/job-123")

		response := JobResponse{Job: Job{ID: "job-123", Comment: "updated comment"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateJob(context.Background(), "job-123", UpdateJobRequest{Comment: "updated comment"})
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "updated comment", result.Job.Comment)
}

func TestUpdateJob_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateJob(context.Background(), "nonexistent", UpdateJobRequest{Comment: "x"})
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestDeleteJob_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "DELETE", r.Method)
		assert.Contains(t, r.URL.Path, "/jobs/job-123")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteJob(context.Background(), "job-123")
	assert.NoError(t, err)
}

func TestDeleteJob_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteJob(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestScheduleJob_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Contains(t, r.URL.Path, "/jobs/schedule")
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		var reqBody ScheduleJobRequest
		err := json.NewDecoder(r.Body).Decode(&reqBody)
		assert.NoError(t, err)
		assert.Equal(t, "topic-123", reqBody.TopicID)

		response := CreateJobResponse{Job: Job{ID: "scheduled-job", TopicID: "topic-123", Status: "new"}}
		w.WriteHeader(http.StatusCreated)
		w.Header().Set("Content-Type", "application/json")
		err = json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.ScheduleJob(context.Background(), "topic-123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "scheduled-job", result.Job.ID)
}

func TestScheduleJob_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, err := w.Write([]byte(`{"error": "bad request"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.ScheduleJob(context.Background(), "bad-topic")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetJobFiles_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/jobs/job-123/files")
		assert.Equal(t, "GET", r.Method)

		response := FilesResponse{
			Meta: Meta{Count: 1},
			Files: []File{
				{ID: "file-1", JobID: "job-123", Name: "results.xml", Mime: "application/xml"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetJobFiles(context.Background(), "job-123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Len(t, result.Files, 1)
	assert.Equal(t, "file-1", result.Files[0].ID)
	assert.Equal(t, "results.xml", result.Files[0].Name)
}

// fakeJobFiles serves totalFiles files for job-123, one page per request, and
// records the offsets requested. A request at failAtOffset gets a 500.
type fakeJobFiles struct {
	t            *testing.T
	totalFiles   int
	failAtOffset *int
	offsets      []string
}

func (f *fakeJobFiles) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	assert.Equal(f.t, "/jobs/job-123/files", r.URL.Path)
	f.offsets = append(f.offsets, r.URL.Query().Get("offset"))

	offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
	assert.NoError(f.t, err)
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	assert.NoError(f.t, err)

	if f.failAtOffset != nil && offset == *f.failAtOffset {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	response := FilesResponse{Meta: Meta{Count: f.totalFiles}}
	for i := offset; i < min(offset+limit, f.totalFiles); i++ {
		response.Files = append(response.Files, File{ID: fmt.Sprintf("file-%d", i), JobID: "job-123"})
	}
	w.Header().Set("Content-Type", "application/json")
	assert.NoError(f.t, json.NewEncoder(w).Encode(response))
}

func TestGetJobFiles_Pagination(t *testing.T) {
	tests := []struct {
		name            string
		totalFiles      int
		expectedOffsets []string
	}{
		{name: "no files", totalFiles: 0, expectedOffsets: []string{"0"}},
		{name: "exactly one page", totalFiles: defaultPageSize, expectedOffsets: []string{"0", strconv.Itoa(defaultPageSize)}},
		{name: "partial second page", totalFiles: defaultPageSize + 5, expectedOffsets: []string{"0", strconv.Itoa(defaultPageSize)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeJobFiles{t: t, totalFiles: tt.totalFiles}
			server := httptest.NewServer(fake)
			defer server.Close()

			client := newTestClient(server.URL)
			result, err := client.GetJobFiles(context.Background(), "job-123")
			assert.NoError(t, err)
			assert.Equal(t, tt.expectedOffsets, fake.offsets)
			assert.Len(t, result.Files, tt.totalFiles)
			assert.Equal(t, tt.totalFiles, result.Meta.Count)
			if tt.totalFiles > 0 {
				assert.Equal(t, fmt.Sprintf("file-%d", tt.totalFiles-1), result.Files[tt.totalFiles-1].ID)
			}
		})
	}
}

func TestGetJobFiles_LaterPageError(t *testing.T) {
	failAt := defaultPageSize
	fake := &fakeJobFiles{t: t, totalFiles: defaultPageSize + 5, failAtOffset: &failAt}
	server := httptest.NewServer(fake)
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetJobFiles(context.Background(), "job-123")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Equal(t, []string{"0", strconv.Itoa(defaultPageSize)}, fake.offsets)
}

func TestFetchJobFiles_InvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte("invalid json"))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	files, err := client.fetchJobFiles(context.Background(), "job-123", 100, 0)
	assert.Error(t, err)
	assert.Empty(t, files.Files)
}

func TestGetJobFiles_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetJobFiles(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetJobStates_WithJobID_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/jobs/job-123/jobstates", r.URL.Path)
		assert.NotContains(t, r.URL.RawQuery, "where=")

		response := JobStatesResponse{
			Meta: Meta{Count: 1},
			JobStates: []JobStateEntry{
				{ID: "js-1", JobID: "job-123", Status: "running"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetJobStates(context.Background(), "job-123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Len(t, result, 1)
	assert.Len(t, result[0].JobStates, 1)
	assert.Equal(t, "js-1", result[0].JobStates[0].ID)
}

func TestGetJobStates_EmptyJobID_Error(t *testing.T) {
	client := newTestClient("http://example.invalid")
	result, err := client.GetJobStates(context.Background(), "")
	assert.ErrorContains(t, err, "job ID is required")
	assert.Nil(t, result)
}

func TestGetJobStates_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, err := w.Write([]byte(`{"error": "server error"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetJobStates(context.Background(), "job-123")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestFetchJobs_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := JobsResponse{
			Meta: Meta{Count: 1},
			Jobs: []Job{{ID: "job-1", Status: "success"}},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.fetchJobs(context.Background(), 100, 0)
	assert.NoError(t, err)
	assert.Len(t, result.Jobs, 1)
	assert.Equal(t, "job-1", result.Jobs[0].ID)
}

func TestFetchJobs_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.fetchJobs(context.Background(), 100, 0)
	assert.Error(t, err)
	assert.Empty(t, result.Jobs)
}

func TestFetchJobs_InvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte("invalid json"))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.fetchJobs(context.Background(), 100, 0)
	assert.Error(t, err)
	assert.Empty(t, result.Jobs)
}

func TestGetComponent_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/components/comp-123")
		assert.Equal(t, "GET", r.Method)

		response := ComponentResponse{Component: Components{ID: "comp-123", Name: "OCP 4.14", Type: "ocp", Version: "4.14.1"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetComponent(context.Background(), "comp-123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "comp-123", result.Component.ID)
	assert.Equal(t, "OCP 4.14", result.Component.Name)
}

func TestGetComponent_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetComponent(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestCreateComponent_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		var reqBody CreateComponentRequest
		err := json.NewDecoder(r.Body).Decode(&reqBody)
		assert.NoError(t, err)
		assert.Equal(t, "OCP 4.15", reqBody.Name)
		assert.Equal(t, "ocp", reqBody.Type)
		assert.Equal(t, "topic-123", reqBody.TopicID)
		assert.Equal(t, "4.15.0", reqBody.Version)

		response := ComponentResponse{Component: Components{ID: "new-comp", Name: "OCP 4.15", Type: "ocp"}}
		w.WriteHeader(http.StatusCreated)
		w.Header().Set("Content-Type", "application/json")
		err = json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.CreateComponent(context.Background(), "OCP 4.15", "ocp", "topic-123", "4.15.0")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "new-comp", result.Component.ID)
}

func TestCreateComponent_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, err := w.Write([]byte(`{"error": "invalid"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.CreateComponent(context.Background(), "bad", "bad", "bad", "bad")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestUpdateComponent_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "PUT", r.Method)
		assert.Contains(t, r.URL.Path, "/components/comp-123")

		response := ComponentResponse{Component: Components{ID: "comp-123", Name: "updated-comp"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateComponent(context.Background(), "comp-123", UpdateComponentRequest{Name: "updated-comp"})
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "updated-comp", result.Component.Name)
}

func TestUpdateComponent_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateComponent(context.Background(), "nonexistent", UpdateComponentRequest{Name: "x"})
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestDeleteComponent_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "DELETE", r.Method)
		assert.Contains(t, r.URL.Path, "/components/comp-123")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteComponent(context.Background(), "comp-123")
	assert.NoError(t, err)
}

func TestDeleteComponent_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteComponent(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetComponentType_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/componenttypes/ct-123")
		assert.Equal(t, "GET", r.Method)

		response := ComponentTypeResponse{ComponentType: ComponentType{ID: "ct-123", Name: "ocp", State: "active"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetComponentType(context.Background(), "ct-123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "ct-123", result.ComponentType.ID)
	assert.Equal(t, "ocp", result.ComponentType.Name)
}

func TestGetComponentType_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetComponentType(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestCreateComponentType_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		response := ComponentTypeResponse{ComponentType: ComponentType{ID: "new-ct", Name: "new-type"}}
		w.WriteHeader(http.StatusCreated)
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.CreateComponentType(context.Background(), "new-type")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "new-ct", result.ComponentType.ID)
}

func TestCreateComponentType_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, err := w.Write([]byte(`{"error": "invalid"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.CreateComponentType(context.Background(), "bad")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestUpdateComponentType_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "PUT", r.Method)
		assert.Contains(t, r.URL.Path, "/componenttypes/ct-123")

		response := ComponentTypeResponse{ComponentType: ComponentType{ID: "ct-123", Name: "updated-ct"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateComponentType(context.Background(), "ct-123", UpdateComponentTypeRequest{Name: "updated-ct"})
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "updated-ct", result.ComponentType.Name)
}

func TestUpdateComponentType_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateComponentType(context.Background(), "nonexistent", UpdateComponentTypeRequest{Name: "x"})
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestDeleteComponentType_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "DELETE", r.Method)
		assert.Contains(t, r.URL.Path, "/componenttypes/ct-123")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteComponentType(context.Background(), "ct-123")
	assert.NoError(t, err)
}

func TestDeleteComponentType_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteComponentType(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetRemoteCIs_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/remotecis")
		assert.Equal(t, "GET", r.Method)

		response := RemoteCIsResponse{
			Meta: Meta{Count: 2},
			RemoteCIs: []RemoteCI{
				{ID: "rci-1", Name: "remoteci-1", TeamID: "team-1"},
				{ID: "rci-2", Name: "remoteci-2", TeamID: "team-2"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetRemoteCIs(context.Background())
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Len(t, result, 1)
	assert.Len(t, result[0].RemoteCIs, 2)
	assert.Equal(t, "rci-1", result[0].RemoteCIs[0].ID)
}

func TestGetRemoteCIs_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, err := w.Write([]byte(`{"error": "server error"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetRemoteCIs(context.Background())
	assert.Error(t, err)
	assert.Empty(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetRemoteCI_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/remotecis/rci-123")
		assert.Equal(t, "GET", r.Method)

		response := RemoteCIResponse{RemoteCI: RemoteCI{ID: "rci-123", Name: "test-remoteci", TeamID: "team-1"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetRemoteCI(context.Background(), "rci-123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "rci-123", result.RemoteCI.ID)
	assert.Equal(t, "test-remoteci", result.RemoteCI.Name)
}

func TestGetRemoteCI_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetRemoteCI(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestCreateRemoteCI_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		var reqBody CreateRemoteCIRequest
		err := json.NewDecoder(r.Body).Decode(&reqBody)
		assert.NoError(t, err)
		assert.Equal(t, "new-remoteci", reqBody.Name)
		assert.Equal(t, "team-1", reqBody.TeamID)

		response := RemoteCIResponse{RemoteCI: RemoteCI{ID: "new-rci", Name: "new-remoteci", TeamID: "team-1"}}
		w.WriteHeader(http.StatusCreated)
		w.Header().Set("Content-Type", "application/json")
		err = json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.CreateRemoteCI(context.Background(), "new-remoteci", "team-1")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "new-rci", result.RemoteCI.ID)
}

func TestCreateRemoteCI_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, err := w.Write([]byte(`{"error": "invalid"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.CreateRemoteCI(context.Background(), "bad", "bad")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestUpdateRemoteCI_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "PUT", r.Method)
		assert.Contains(t, r.URL.Path, "/remotecis/rci-123")

		response := RemoteCIResponse{RemoteCI: RemoteCI{ID: "rci-123", Name: "updated-remoteci"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateRemoteCI(context.Background(), "rci-123", UpdateRemoteCIRequest{Name: "updated-remoteci"})
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "updated-remoteci", result.RemoteCI.Name)
}

func TestUpdateRemoteCI_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateRemoteCI(context.Background(), "nonexistent", UpdateRemoteCIRequest{Name: "x"})
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestDeleteRemoteCI_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "DELETE", r.Method)
		assert.Contains(t, r.URL.Path, "/remotecis/rci-123")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteRemoteCI(context.Background(), "rci-123")
	assert.NoError(t, err)
}

func TestDeleteRemoteCI_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteRemoteCI(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetTeams_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/teams")
		assert.Equal(t, "GET", r.Method)

		response := TeamsResponse{
			Meta: Meta{Count: 2},
			Teams: []Team{
				{ID: "team-1", Name: "Team Alpha"},
				{ID: "team-2", Name: "Team Beta"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetTeams(context.Background())
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Len(t, result, 1)
	assert.Len(t, result[0].Teams, 2)
	assert.Equal(t, "team-1", result[0].Teams[0].ID)
	assert.Equal(t, "Team Alpha", result[0].Teams[0].Name)
}

func TestGetTeams_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, err := w.Write([]byte(`{"error": "server error"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetTeams(context.Background())
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetTeam_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/teams/team-123")
		assert.Equal(t, "GET", r.Method)

		response := TeamResponse{Team: Team{ID: "team-123", Name: "Test Team"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetTeam(context.Background(), "team-123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "team-123", result.Team.ID)
	assert.Equal(t, "Test Team", result.Team.Name)
}

func TestGetTeam_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetTeam(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestCreateTeam_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		var reqBody CreateTeamRequest
		err := json.NewDecoder(r.Body).Decode(&reqBody)
		assert.NoError(t, err)
		assert.Equal(t, "New Team", reqBody.Name)

		response := TeamResponse{Team: Team{ID: "new-team", Name: "New Team"}}
		w.WriteHeader(http.StatusCreated)
		w.Header().Set("Content-Type", "application/json")
		err = json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.CreateTeam(context.Background(), "New Team")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "new-team", result.Team.ID)
}

func TestCreateTeam_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, err := w.Write([]byte(`{"error": "invalid"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.CreateTeam(context.Background(), "bad")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestUpdateTeam_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "PUT", r.Method)
		assert.Contains(t, r.URL.Path, "/teams/team-123")

		response := TeamResponse{Team: Team{ID: "team-123", Name: "Updated Team"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateTeam(context.Background(), "team-123", UpdateTeamRequest{Name: "Updated Team"})
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "Updated Team", result.Team.Name)
}

func TestUpdateTeam_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateTeam(context.Background(), "nonexistent", UpdateTeamRequest{Name: "x"})
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestDeleteTeam_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "DELETE", r.Method)
		assert.Contains(t, r.URL.Path, "/teams/team-123")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteTeam(context.Background(), "team-123")
	assert.NoError(t, err)
}

func TestDeleteTeam_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteTeam(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetUsers_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/users")
		assert.Equal(t, "GET", r.Method)

		response := UsersResponse{
			Meta: Meta{Count: 2},
			Users: []User{
				{ID: "user-1", Name: "alice", Email: "alice@example.com"},
				{ID: "user-2", Name: "bob", Email: "bob@example.com"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetUsers(context.Background())
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Len(t, result, 1)
	assert.Len(t, result[0].Users, 2)
	assert.Equal(t, "user-1", result[0].Users[0].ID)
	assert.Equal(t, "alice", result[0].Users[0].Name)
}

func TestGetUsers_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, err := w.Write([]byte(`{"error": "server error"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetUsers(context.Background())
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetUser_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/users/user-123")
		assert.Equal(t, "GET", r.Method)

		response := UserResponse{User: User{ID: "user-123", Name: "testuser", Email: "test@example.com"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetUser(context.Background(), "user-123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "user-123", result.User.ID)
	assert.Equal(t, "testuser", result.User.Name)
}

func TestGetUser_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetUser(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestCreateUser_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		var reqBody CreateUserRequest
		err := json.NewDecoder(r.Body).Decode(&reqBody)
		assert.NoError(t, err)
		assert.Equal(t, "newuser", reqBody.Name)
		assert.Equal(t, "new@example.com", reqBody.Email)
		assert.Equal(t, "New User", reqBody.Fullname)
		assert.Equal(t, "team-1", reqBody.TeamID)

		response := UserResponse{User: User{ID: "new-user", Name: "newuser", Email: "new@example.com"}}
		w.WriteHeader(http.StatusCreated)
		w.Header().Set("Content-Type", "application/json")
		err = json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.CreateUser(context.Background(), "newuser", "new@example.com", "New User", "team-1", "password123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "new-user", result.User.ID)
}

func TestCreateUser_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, err := w.Write([]byte(`{"error": "invalid"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.CreateUser(context.Background(), "bad", "bad", "bad", "bad", "bad")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestUpdateUser_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "PUT", r.Method)
		assert.Contains(t, r.URL.Path, "/users/user-123")

		response := UserResponse{User: User{ID: "user-123", Name: "updated-user", Email: "updated@example.com"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateUser(context.Background(), "user-123", UpdateUserRequest{Name: "updated-user", Email: "updated@example.com"})
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "updated-user", result.User.Name)
}

func TestUpdateUser_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.UpdateUser(context.Background(), "nonexistent", UpdateUserRequest{Name: "x"})
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestDeleteUser_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "DELETE", r.Method)
		assert.Contains(t, r.URL.Path, "/users/user-123")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteUser(context.Background(), "user-123")
	assert.NoError(t, err)
}

func TestDeleteUser_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteUser(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetProducts_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/products")
		assert.Equal(t, "GET", r.Method)

		response := ProductsResponse{
			Meta: Meta{Count: 2},
			Products: []Product{
				{ID: "prod-1", Name: "RHEL", Label: "rhel"},
				{ID: "prod-2", Name: "OpenShift", Label: "ocp"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetProducts(context.Background())
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Len(t, result, 1)
	assert.Len(t, result[0].Products, 2)
	assert.Equal(t, "prod-1", result[0].Products[0].ID)
	assert.Equal(t, "RHEL", result[0].Products[0].Name)
}

func TestGetProducts_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, err := w.Write([]byte(`{"error": "server error"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetProducts(context.Background())
	assert.Error(t, err)
	assert.Empty(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetProduct_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/products/prod-123")
		assert.Equal(t, "GET", r.Method)

		response := ProductResponse{Product: Product{ID: "prod-123", Name: "OpenShift", Label: "ocp"}}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetProduct(context.Background(), "prod-123")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "prod-123", result.Product.ID)
	assert.Equal(t, "OpenShift", result.Product.Name)
}

func TestGetProduct_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	result, err := client.GetProduct(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestGetFile_Success(t *testing.T) {
	expectedContent := []byte("file content bytes here")
	expectedContentType := "application/xml"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/files/file-123/content", r.URL.Path)
		assert.Equal(t, "GET", r.Method)

		w.Header().Set("Content-Type", expectedContentType)
		_, err := w.Write(expectedContent)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	content, contentType, err := client.GetFile(context.Background(), "file-123")
	assert.NoError(t, err)
	assert.Equal(t, expectedContent, content)
	assert.Equal(t, expectedContentType, contentType)
}

func TestGetFileTo_Streams(t *testing.T) {
	expectedContent := []byte("streamed file content")
	var buf bytes.Buffer

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/files/file-123/content", r.URL.Path)
		w.Header().Set("Content-Type", "application/pdf")
		_, err := w.Write(expectedContent)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	contentType, size, err := client.GetFileTo(context.Background(), "file-123", &buf)
	assert.NoError(t, err)
	assert.Equal(t, "application/pdf", contentType)
	assert.Equal(t, int64(len(expectedContent)), size)
	assert.Equal(t, expectedContent, buf.Bytes())
}

func TestGetFileTo_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, err := w.Write([]byte(`{"error": "boom"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	contentType, size, err := client.GetFileTo(context.Background(), "file-123", io.Discard)
	assert.Error(t, err)
	assert.Empty(t, contentType)
	assert.Zero(t, size)
}

func TestGetFile_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	content, contentType, err := client.GetFile(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Nil(t, content)
	assert.Empty(t, contentType)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestDeleteFile_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "DELETE", r.Method)
		assert.Contains(t, r.URL.Path, "/files/file-123")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteFile(context.Background(), "file-123")
	assert.NoError(t, err)
}

func TestDeleteFile_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"error": "not found"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	err := client.DeleteFile(context.Background(), "nonexistent")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestUploadFile_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/files", r.URL.Path)
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "job-123", r.Header.Get("DCI-JOB-ID"))
		assert.Equal(t, "test.xml", r.Header.Get("DCI-NAME"))
		assert.Equal(t, "application/xml", r.Header.Get("DCI-MIME"))

		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Equal(t, "<test>content</test>", string(body))
		assert.Equal(t, int64(len(body)), r.ContentLength)

		response := UploadFileResponse{}
		response.File.ID = "file-456"
		response.File.JobID = "job-123"
		response.File.Name = "test.xml"
		response.File.Mime = "application/xml"

		w.WriteHeader(http.StatusCreated)
		w.Header().Set("Content-Type", "application/json")
		err = json.NewEncoder(w).Encode(response)
		assert.NoError(t, err)
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "test.xml")
	err := os.WriteFile(filePath, []byte("<test>content</test>"), 0600)
	assert.NoError(t, err)

	client := newTestClient(server.URL)
	result, err := client.UploadFile(context.Background(), "job-123", filePath, "application/xml")
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "file-456", result.File.ID)
	assert.Equal(t, "job-123", result.File.JobID)
	assert.Equal(t, "test.xml", result.File.Name)
}

// failOnceTransport fails the first round trip with a transport error, then
// delegates to its base transport.
type failOnceTransport struct {
	base  http.RoundTripper
	calls int32
}

func (t *failOnceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if atomic.AddInt32(&t.calls, 1) == 1 {
		return nil, errors.New("simulated connection reset")
	}
	return t.base.RoundTrip(req)
}

func TestUploadFile_RetriesByReopeningFile(t *testing.T) {
	var receivedBodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		receivedBodies = append(receivedBodies, string(body))
		w.WriteHeader(http.StatusCreated)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(UploadFileResponse{})
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "results.xml")
	content := "<testsuites><testsuite/></testsuites>"
	assert.NoError(t, os.WriteFile(filePath, []byte(content), 0600))

	client := newTestClient(server.URL)
	transport := &failOnceTransport{base: http.DefaultTransport}
	client.httpClient = &http.Client{Transport: transport}
	client.MaxRetries = 2

	_, err := client.UploadFile(context.Background(), "job-123", filePath, "application/xml")
	assert.NoError(t, err)
	assert.Equal(t, int32(2), atomic.LoadInt32(&transport.calls), "transport should be retried once")
	assert.Equal(t, []string{content}, receivedBodies, "the retried request must carry the full file")
}

func TestUploadFile_FileNotFound(t *testing.T) {
	client := &Client{BaseURL: "http://localhost", AccessKey: "testKey", SecretKey: "testSecret", httpClient: &http.Client{}, MaxRetries: 1}
	result, err := client.UploadFile(context.Background(), "job-123", "/nonexistent/path/file.xml", "application/xml")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "error reading file")
}

func TestUploadFile_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, err := w.Write([]byte(`{"error": "bad request"}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "test.xml")
	err := os.WriteFile(filePath, []byte("content"), 0600)
	assert.NoError(t, err)

	client := newTestClient(server.URL)
	result, err := client.UploadFile(context.Background(), "bad-job", filePath, "application/xml")
	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "HTTP")
}

func TestDoRequest_RetryOn500(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, err := w.Write([]byte(`{"ok": true}`))
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := &Client{BaseURL: server.URL, AccessKey: "testKey", SecretKey: "testSecret", httpClient: &http.Client{}, MaxRetries: 3}
	resp, err := client.doRequest(context.Background(), "GET", server.URL+"/test", nil, nil)
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 3, attempts)
	defer func() { _ = resp.Body.Close() }()
}

func TestDoRequest_NoRetryOn4xx(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	client := &Client{BaseURL: server.URL, AccessKey: "testKey", SecretKey: "testSecret", httpClient: &http.Client{}, MaxRetries: 3}
	resp, err := client.doRequest(context.Background(), "GET", server.URL+"/test", nil, nil)
	assert.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, 1, attempts)
	defer func() { _ = resp.Body.Close() }()
}

func TestDoRequest_RetriesGETOn429(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := &Client{BaseURL: server.URL, AccessKey: "testKey", SecretKey: "testSecret", httpClient: &http.Client{}, MaxRetries: 3}
	resp, err := client.doRequest(context.Background(), http.MethodGet, server.URL+"/test", nil, nil)
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 2, attempts)
	defer func() { _ = resp.Body.Close() }()
}

func TestDoRequest_DoesNotRetryPOSTOn429(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	client := &Client{BaseURL: server.URL, AccessKey: "testKey", SecretKey: "testSecret", httpClient: &http.Client{}, MaxRetries: 3}
	_, err := client.CreateTopic(context.Background(), "topic", "550e8400-e29b-41d4-a716-446655440000", nil)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP 429")
	assert.Contains(t, err.Error(), "Rate limited by the DCI API")
	assert.Equal(t, 1, attempts)
}

func TestDoRequest_HonorsRetryAfterOn503(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := &Client{BaseURL: server.URL, AccessKey: "testKey", SecretKey: "testSecret", httpClient: &http.Client{}, MaxRetries: 3}
	start := time.Now()
	resp, err := client.doRequest(context.Background(), http.MethodGet, server.URL+"/test", nil, nil)
	elapsed := time.Since(start)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 2, attempts)
	// Retry-After: 0 overrides the ~1s local backoff.
	assert.Less(t, elapsed, 500*time.Millisecond)
	defer func() { _ = resp.Body.Close() }()
}

func TestDoRequest_Exhausted429IsRateLimited(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	client := &Client{BaseURL: server.URL, AccessKey: "testKey", SecretKey: "testSecret", httpClient: &http.Client{}, MaxRetries: 1}
	_, err := client.GetIdentity(context.Background())
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP 429")
	assert.Contains(t, err.Error(), "Rate limited by the DCI API")
	assert.Equal(t, 1, attempts)
}

func TestSetRequestTimeout(t *testing.T) {
	client := NewClient("key", "secret")
	assert.Equal(t, DefaultRequestTimeout, client.RequestTimeout)
	assert.Equal(t, 3, client.MaxRetries)

	client.SetRequestTimeout(5 * time.Second)
	assert.Equal(t, 5*time.Second, client.RequestTimeout)
	assert.Equal(t, 5*time.Second, client.httpClient.Timeout)

	transport, ok := client.httpClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", client.httpClient.Transport)
	}
	assert.Equal(t, 5*time.Second, transport.ResponseHeaderTimeout)
}

func TestSetRequestTimeoutWithoutHTTPClient(t *testing.T) {
	client := &Client{}
	assert.NotPanics(t, func() { client.SetRequestTimeout(time.Second) })
	assert.Equal(t, time.Second, client.RequestTimeout)
}
func TestGetRemoteCIsByNameSendsFilter(t *testing.T) {
	var query string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query().Get("query")
		_ = json.NewEncoder(w).Encode(RemoteCIsResponse{RemoteCIs: []RemoteCI{{ID: "rci-1", Name: "runner"}}})
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	responses, err := client.GetRemoteCIsByName(context.Background(), "runner")
	assert.NoError(t, err)
	assert.Equal(t, "ilike(name,%runner%)", query)
	assert.Len(t, responses, 1)
	assert.Equal(t, "runner", responses[0].RemoteCIs[0].Name)
}

func TestGetProductsByNameSendsFilter(t *testing.T) {
	var query string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query().Get("query")
		_ = json.NewEncoder(w).Encode(ProductsResponse{Products: []Product{{ID: "p-1", Name: "OpenShift"}}})
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	responses, err := client.GetProductsByName(context.Background(), "OpenShift")
	assert.NoError(t, err)
	assert.Equal(t, "ilike(name,%OpenShift%)", query)
	assert.Len(t, responses, 1)
	assert.Equal(t, "OpenShift", responses[0].Products[0].Name)
}

func TestBuildNameQueryEscapesWildcards(t *testing.T) {
	assert.Equal(t, "", buildNameQuery(""))
	assert.Equal(t, "ilike(name,%100\\%%)", buildNameQuery("100%"))
	assert.Equal(t, "ilike(name,%a\\_b%)", buildNameQuery("a_b"))
}

func TestNameFiltersUseIlikeQuery(t *testing.T) {
	tests := []struct {
		name string
		call func(*Client) error
	}{
		{name: "topics", call: func(c *Client) error {
			_, err := c.GetTopicsByName(context.Background(), "OCP")
			return err
		}},
		{name: "teams", call: func(c *Client) error {
			_, err := c.GetTeamsFiltered(context.Background(), "core")
			return err
		}},
		{name: "users", call: func(c *Client) error {
			_, err := c.GetUsersFiltered(context.Background(), "alice")
			return err
		}},
		{name: "components", call: func(c *Client) error {
			_, err := c.GetComponentsFiltered(context.Background(), "topic-1", "ocp", "4.17")
			return err
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var query, where string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query = r.URL.Query().Get("query")
				where = r.URL.Query().Get("where")
				_, _ = w.Write([]byte(`{}`))
			}))
			defer server.Close()

			client := newTestClient(server.URL)
			assert.NoError(t, tt.call(client))
			assert.Contains(t, query, "ilike(name,%")
			if tt.name == "components" {
				assert.Equal(t, "topic_id:topic-1,type:ocp", where)
			}
		})
	}
}

func TestDoRequestVerboseLogging(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	var buf bytes.Buffer
	client := &Client{
		BaseURL: server.URL, AccessKey: "testKey", SecretKey: "testSecret",
		httpClient: &http.Client{}, MaxRetries: 1, Verbose: true, LogWriter: &buf,
	}

	resp, err := client.doRequest(context.Background(), http.MethodGet, server.URL+"/test", nil, nil)
	assert.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	assert.Contains(t, buf.String(), "[VERBOSE] GET "+server.URL+"/test")
	assert.Contains(t, buf.String(), "-> 200")
}

func TestDoRequestVerboseLogsRetries(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	var buf bytes.Buffer
	client := &Client{
		BaseURL: server.URL, AccessKey: "testKey", SecretKey: "testSecret",
		httpClient: &http.Client{}, MaxRetries: 2, Verbose: true, LogWriter: &buf,
	}

	resp, err := client.doRequest(context.Background(), http.MethodGet, server.URL+"/test", nil, nil)
	assert.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	assert.Contains(t, buf.String(), "retry 1 for GET")
}

func TestDoRequestVerboseLogsErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	var buf bytes.Buffer
	client := &Client{
		BaseURL: server.URL, AccessKey: "testKey", SecretKey: "testSecret",
		httpClient: &http.Client{}, MaxRetries: 1, Verbose: true, LogWriter: &buf,
	}

	resp, err := client.doRequest(context.Background(), http.MethodGet, server.URL+"/test", nil, nil)
	assert.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	transportErrClient := &Client{
		BaseURL: "http://127.0.0.1:0", AccessKey: "testKey", SecretKey: "testSecret",
		httpClient: &http.Client{}, MaxRetries: 1, Verbose: true, LogWriter: &buf,
	}
	_, err = transportErrClient.doRequest(context.Background(), http.MethodGet, "http://127.0.0.1:0/test", nil, nil) //nolint:bodyclose // response is nil on transport error
	assert.Error(t, err)
	assert.Contains(t, buf.String(), "-> error after")
}

func TestDoRequestQuietByDefault(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	var buf bytes.Buffer
	client := &Client{
		BaseURL: server.URL, AccessKey: "testKey", SecretKey: "testSecret",
		httpClient: &http.Client{}, MaxRetries: 1, LogWriter: &buf,
	}

	resp, err := client.doRequest(context.Background(), http.MethodGet, server.URL+"/test", nil, nil)
	assert.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Empty(t, buf.String())
}

const testUUID = "550e8400-e29b-41d4-a716-446655440000"

func TestUpdateAndDeleteSendIfMatch(t *testing.T) {
	var gotMethod, gotIfMatch, gotContentType string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotIfMatch, gotContentType = r.Method, r.Header.Get("If-Match"), r.Header.Get("Content-Type")
		switch r.Method {
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			_ = json.NewEncoder(w).Encode(TopicResponse{Topic: Topic{ID: "topic-1"}})
		}
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	_, err := client.UpdateTopic(context.Background(), testUUID, UpdateTopicRequest{Name: "renamed"}, WithIfMatch("etag-123"))
	assert.NoError(t, err)
	assert.Equal(t, http.MethodPut, gotMethod)
	assert.Equal(t, "etag-123", gotIfMatch)
	assert.Equal(t, "application/json", gotContentType, "Content-Type must survive request options")

	assert.NoError(t, client.DeleteTopic(context.Background(), testUUID, WithIfMatch("etag-456")))
	assert.Equal(t, http.MethodDelete, gotMethod)
	assert.Equal(t, "etag-456", gotIfMatch)

	// Without options no If-Match header is sent.
	assert.NoError(t, client.DeleteTopic(context.Background(), testUUID))
	assert.Empty(t, gotIfMatch)
}

func TestDeleteComponentSendsIfMatch(t *testing.T) {
	var gotIfMatch string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotIfMatch = r.Header.Get("If-Match")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	assert.NoError(t, client.DeleteComponent(context.Background(), testUUID, WithIfMatch("etag-comp")))
	assert.Equal(t, "etag-comp", gotIfMatch)
}

func TestUserAgentHeader(t *testing.T) {
	var gotUserAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUserAgent = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := newTestClient(server.URL)

	get := func(headers map[string]string) {
		t.Helper()
		resp, err := client.doRequest(context.Background(), http.MethodGet, server.URL+"/test", nil, headers)
		assert.NoError(t, err)
		if err == nil {
			_ = resp.Body.Close()
		}
	}

	// Default value.
	get(nil)
	assert.Equal(t, "go-dci", gotUserAgent)

	// Overridden value.
	old := UserAgent
	UserAgent = "go-dci/1.2.3"
	t.Cleanup(func() { UserAgent = old })
	get(nil)
	assert.Equal(t, "go-dci/1.2.3", gotUserAgent)

	// A caller-supplied User-Agent wins.
	get(map[string]string{"User-Agent": "custom-agent"})
	assert.Equal(t, "custom-agent", gotUserAgent)
}

func TestRequestHeadersWithoutOptions(t *testing.T) {
	assert.Empty(t, requestHeaders(nil))
}

func TestGetJobsByDateFiltersEndDate(t *testing.T) {
	startDate := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	endDate := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jobs := []Job{
			{ID: "before-start", CreatedAt: startDate.Add(-time.Hour).Format(dateFormat)},
			{ID: "in-range", CreatedAt: startDate.Add(time.Hour).Format(dateFormat)},
			{ID: "after-end", CreatedAt: endDate.Add(time.Hour).Format(dateFormat)},
			{ID: "unparseable", CreatedAt: "not-a-timestamp"},
			{ID: "at-start", CreatedAt: startDate.Format(dateFormat)},
			{ID: "at-end", CreatedAt: endDate.Format(dateFormat)},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(JobsResponse{Jobs: jobs})
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	responses, err := client.GetJobsByDate(context.Background(), startDate, endDate)
	assert.NoError(t, err)
	assert.Len(t, responses, 1)

	var ids []string
	for _, job := range responses[0].Jobs {
		ids = append(ids, job.ID)
	}
	assert.Equal(t, []string{"in-range", "unparseable", "at-start"}, ids,
		"the window is [startDate, endDate); unparseable timestamps are kept")
}

func TestGetJobsByDateStopsBeforeStart(t *testing.T) {
	startDate := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	endDate := startDate.AddDate(0, 1, 0)

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		jobs := make([]Job, defaultPageSize)
		if requests == 1 {
			for i := range jobs {
				jobs[i] = Job{ID: fmt.Sprintf("new-%d", i), CreatedAt: startDate.Add(time.Hour).Format(dateFormat)}
			}
		} else {
			// Entirely older than startDate: the scan must stop here and drop the page.
			for i := range jobs {
				jobs[i] = Job{ID: fmt.Sprintf("old-%d", i), CreatedAt: startDate.Add(-time.Hour).Format(dateFormat)}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(JobsResponse{Jobs: jobs})
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	responses, err := client.GetJobsByDate(context.Background(), startDate, endDate)
	assert.NoError(t, err)
	assert.Equal(t, 2, requests, "pagination should stop after the page older than startDate")
	assert.Len(t, responses, 2)

	total := 0
	for _, response := range responses {
		total += len(response.Jobs)
	}
	assert.Equal(t, defaultPageSize, total, "only the in-range page should be returned")
}
