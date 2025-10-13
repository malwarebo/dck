package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
)

type MockDockerClient struct {
	containers []types.Container
	err        error
}

func (m *MockDockerClient) ContainerList(ctx context.Context, options container.ListOptions) ([]types.Container, error) {
	if m.err != nil {
		return nil, m.err
	}

	if !options.All {
		var running []types.Container
		for _, c := range m.containers {
			if c.State == "running" {
				running = append(running, c)
			}
		}
		return running, nil
	}

	return m.containers, nil
}

func (m *MockDockerClient) ContainerKill(ctx context.Context, containerID, signal string) error {
	return m.err
}

func (m *MockDockerClient) ContainerLogs(ctx context.Context, containerID string, options container.LogsOptions) (io.ReadCloser, error) {
	if m.err != nil {
		return nil, m.err
	}
	return io.NopCloser(bytes.NewBufferString("test log output")), nil
}

func (m *MockDockerClient) ContainerStart(ctx context.Context, containerID string, options container.StartOptions) error {
	return m.err
}

func (m *MockDockerClient) ContainerRestart(ctx context.Context, containerID string, options container.StopOptions) error {
	return m.err
}

func (m *MockDockerClient) ContainerExecCreate(ctx context.Context, containerID string, config container.ExecOptions) (container.ExecCreateResponse, error) {
	if m.err != nil {
		return container.ExecCreateResponse{}, m.err
	}
	return container.ExecCreateResponse{ID: "exec123"}, nil
}

func (m *MockDockerClient) ContainerExecAttach(ctx context.Context, execID string, config container.ExecAttachOptions) (types.HijackedResponse, error) {
	if m.err != nil {
		return types.HijackedResponse{}, m.err
	}
	return types.HijackedResponse{}, nil
}

func (m *MockDockerClient) ContainerExecInspect(ctx context.Context, execID string) (container.ExecInspect, error) {
	if m.err != nil {
		return container.ExecInspect{}, m.err
	}
	return container.ExecInspect{ExitCode: 0}, nil
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		length   int
		expected string
	}{
		{"Short string", "test", 10, "test"},
		{"Long string", "verylongstring", 5, "veryl"},
		{"Empty string", "", 3, ""},
		{"Image with registry", "registry.example.com/myapp:v1.0", 15, "myapp:v1.0"},
		{"Long image name", "development_environment-monorail", 20, "development_environm"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := truncate(tc.input, tc.length)
			if result != tc.expected {
				t.Errorf("truncate(%q, %d) = %q; expected %q", tc.input, tc.length, result, tc.expected)
			}
		})
	}
}

func TestListContainers(t *testing.T) {
	originalStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	mockContainers := []types.Container{
		{
			ID:     "container1234567890",
			Names:  []string{"/test-container"},
			State:  "running",
			Status: "Up 2 hours",
			Image:  "nginx:latest",
			Ports:  []types.Port{{PrivatePort: 80, PublicPort: 8080, Type: "tcp"}},
		},
	}

	mockClient := &MockDockerClient{containers: mockContainers}
	ctx := context.Background()

	listContainers(mockClient, ctx, false, "")

	w.Close()
	os.Stdout = originalStdout
	var output bytes.Buffer
	io.Copy(&output, r)

	outputStr := output.String()

	expectedID := "container1"
	if !strings.Contains(outputStr, expectedID) {
		t.Errorf("Expected output to contain container ID '%s', got: %s", expectedID, outputStr)
	}

	if !strings.Contains(outputStr, "test-container") {
		t.Errorf("Expected output to contain container name, got: %s", outputStr)
	}

	if !strings.Contains(outputStr, "nginx:latest") {
		t.Errorf("Expected output to contain image name, got: %s", outputStr)
	}

	if len(outputStr) < 10 {
		t.Errorf("Output is too short, expected more content, got: %s", outputStr)
	}
}

func TestListContainersWithAll(t *testing.T) {
	originalStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	mockContainers := []types.Container{
		{
			ID:     "container1234567890",
			Names:  []string{"/test-container-1"},
			State:  "running",
			Status: "Up 2 hours",
			Image:  "nginx:latest",
			Ports:  []types.Port{},
		},
		{
			ID:     "container9876543210",
			Names:  []string{"/test-container-2"},
			State:  "exited",
			Status: "Exited (0) 1 hour ago",
			Image:  "redis:latest",
			Ports:  []types.Port{},
		},
	}

	mockClient := &MockDockerClient{containers: mockContainers}
	ctx := context.Background()

	listContainers(mockClient, ctx, true, "")

	w.Close()
	os.Stdout = originalStdout
	var output bytes.Buffer
	io.Copy(&output, r)

	outputStr := output.String()

	if !strings.Contains(outputStr, "test-container-1") {
		t.Errorf("Expected output to contain running container")
	}

	if !strings.Contains(outputStr, "test-container-2") {
		t.Errorf("Expected output to contain stopped container")
	}
}

func TestNoContainers(t *testing.T) {
	originalStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	mockClient := &MockDockerClient{containers: []types.Container{}}
	ctx := context.Background()

	listContainers(mockClient, ctx, false, "")

	w.Close()
	os.Stdout = originalStdout
	var output bytes.Buffer
	io.Copy(&output, r)

	outputStr := output.String()
	if !strings.Contains(outputStr, "No running containers found") {
		t.Errorf("Expected 'No running containers found' message, got: %s", outputStr)
	}
}

func TestRunContainer(t *testing.T) {
	originalStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	mockClient := &MockDockerClient{}
	ctx := context.Background()
	containerID := "test-container-123456"

	runContainer(mockClient, ctx, containerID)

	w.Close()
	os.Stdout = originalStdout
	var output bytes.Buffer
	io.Copy(&output, r)

	outputStr := output.String()
	expectedMsg := "Container test-contain started"
	if !strings.Contains(outputStr, expectedMsg) {
		t.Errorf("Expected '%s', got: '%s'", expectedMsg, outputStr)
	}
}

func TestRestartContainer(t *testing.T) {
	originalStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	mockClient := &MockDockerClient{}
	ctx := context.Background()
	containerID := "test-container-123456"

	restartContainer(mockClient, ctx, containerID)

	w.Close()
	os.Stdout = originalStdout
	var output bytes.Buffer
	io.Copy(&output, r)

	outputStr := output.String()
	expectedMsg := "Container test-contain restarted"
	if !strings.Contains(outputStr, expectedMsg) {
		t.Errorf("Expected '%s', got: '%s'", expectedMsg, outputStr)
	}
}

func TestKillContainer(t *testing.T) {
	originalStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	mockClient := &MockDockerClient{}
	ctx := context.Background()
	containerID := "test-container-123456"

	killContainer(mockClient, ctx, containerID)

	w.Close()
	os.Stdout = originalStdout
	var output bytes.Buffer
	io.Copy(&output, r)

	outputStr := output.String()
	expectedMsg := "Container test-contain killed"
	if !strings.Contains(outputStr, expectedMsg) {
		t.Errorf("Expected '%s', got: '%s'", expectedMsg, outputStr)
	}
}

func TestFindContainer(t *testing.T) {
	mockContainers := []types.Container{
		{
			ID:     "abc123def456",
			Names:  []string{"/my-nginx-container"},
			State:  "running",
			Status: "Up 2 hours",
		},
		{
			ID:     "def456ghi789",
			Names:  []string{"/my-redis-container"},
			State:  "exited",
			Status: "Exited (0) 1 hour ago",
		},
		{
			ID:     "ghi789jkl012",
			Names:  []string{"/my-postgres-db"},
			State:  "running",
			Status: "Up 5 hours",
		},
	}

	mockClient := &MockDockerClient{containers: mockContainers}
	ctx := context.Background()

	tests := []struct {
		name        string
		ref         string
		expectError bool
		expectedID  string
	}{
		{"Find by full ID", "abc123def456", false, "abc123def456"},
		{"Find by partial ID", "abc123", false, "abc123def456"},
		{"Find by exact name", "my-nginx-container", false, "abc123def456"},
		{"Find by partial name", "nginx", false, "abc123def456"},
		{"Find by partial name (case insensitive)", "NGINX", false, "abc123def456"},
		{"Find stopped container", "redis", false, "def456ghi789"},
		{"Not found", "nonexistent", true, ""},
		{"Multiple matches - should error", "my-", true, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			container, err := findContainer(mockClient, ctx, tt.ref)

			if tt.expectError {
				if err == nil {
					t.Errorf("Expected error but got none")
				}
			} else {
				if err != nil {
					t.Errorf("Unexpected error: %v", err)
				}
				if container == nil {
					t.Errorf("Expected container but got nil")
				} else if container.ID != tt.expectedID {
					t.Errorf("Expected container ID %s, got %s", tt.expectedID, container.ID)
				}
			}
		})
	}
}

func TestFilterContainers(t *testing.T) {
	containers := []types.Container{
		{
			ID:     "abc123",
			Names:  []string{"/nginx-web"},
			State:  "running",
			Status: "Up 2 hours",
		},
		{
			ID:     "def456",
			Names:  []string{"/redis-cache"},
			State:  "exited",
			Status: "Exited (0) 1 hour ago",
		},
		{
			ID:     "ghi789",
			Names:  []string{"/postgres-db"},
			State:  "running",
			Status: "Up 5 hours",
		},
	}

	tests := []struct {
		name     string
		filter   string
		expected int
	}{
		{"Filter by name", "nginx", 1},
		{"Filter by state", "running", 2},
		{"Filter by state exited", "exited", 1},
		{"No match", "nonexistent", 0},
		{"Multiple matches", "running", 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filtered := filterContainers(containers, tt.filter)
			if len(filtered) != tt.expected {
				t.Errorf("Expected %d containers, got %d", tt.expected, len(filtered))
			}
		})
	}
}

func TestMin(t *testing.T) {
	tests := []struct {
		name     string
		a        int
		b        int
		expected int
	}{
		{"First smaller", 5, 10, 5},
		{"Second smaller", 10, 5, 5},
		{"Equal", 7, 7, 7},
		{"Negative numbers", -5, -10, -10},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := min(tc.a, tc.b)
			if result != tc.expected {
				t.Errorf("min(%d, %d) = %d; expected %d", tc.a, tc.b, result, tc.expected)
			}
		})
	}
}

func TestCalculateColumnWidths(t *testing.T) {
	tests := []struct {
		name      string
		termWidth int
		minValid  bool
	}{
		{"Wide terminal", 200, true},
		{"Normal terminal", 120, true},
		{"Narrow terminal", 80, true},
		{"Very narrow", 60, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cols := calculateColumnWidths(tc.termWidth)

			if tc.minValid {
				if cols.id < 10 || cols.name < 10 || cols.image < 10 || cols.ports < 10 {
					t.Errorf("Columns too small for terminal width %d: %+v", tc.termWidth, cols)
				}
			}
		})
	}
}

func TestFormatPorts(t *testing.T) {
	tests := []struct {
		name     string
		ports    []types.Port
		expected string
	}{
		{
			name:     "No ports",
			ports:    []types.Port{},
			expected: "-",
		},
		{
			name: "Single port",
			ports: []types.Port{
				{PrivatePort: 80, PublicPort: 8080, Type: "tcp"},
			},
			expected: "8080->80/tcp",
		},
		{
			name: "Multiple ports",
			ports: []types.Port{
				{PrivatePort: 80, PublicPort: 8080, Type: "tcp"},
				{PrivatePort: 443, PublicPort: 8443, Type: "tcp"},
			},
			expected: "8080->80/tcp, 8443->443/tcp",
		},
		{
			name: "More than 2 ports",
			ports: []types.Port{
				{PrivatePort: 80, PublicPort: 8080, Type: "tcp"},
				{PrivatePort: 443, PublicPort: 8443, Type: "tcp"},
				{PrivatePort: 3000, PublicPort: 3000, Type: "tcp"},
			},
			expected: "8080->80/tcp, 8443->443/tcp, ...",
		},
		{
			name: "Port without public mapping",
			ports: []types.Port{
				{PrivatePort: 80, PublicPort: 0, Type: "tcp"},
			},
			expected: "80/tcp",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatPorts(tt.ports)
			if result != tt.expected {
				t.Errorf("Expected %q, got %q", tt.expected, result)
			}
		})
	}
}
