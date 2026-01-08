package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/fatih/color"
	"github.com/spf13/pflag"
)

const (
	minTerminalWidth = 80
	defaultWidth     = 120
)

type DockerClient interface {
	ContainerList(ctx context.Context, options container.ListOptions) ([]types.Container, error)
	ContainerKill(ctx context.Context, containerID, signal string) error
	ContainerLogs(ctx context.Context, containerID string, options container.LogsOptions) (io.ReadCloser, error)
	ContainerStart(ctx context.Context, containerID string, options container.StartOptions) error
	ContainerRestart(ctx context.Context, containerID string, options container.StopOptions) error
	ContainerExecCreate(ctx context.Context, containerID string, config container.ExecOptions) (container.ExecCreateResponse, error)
	ContainerExecAttach(ctx context.Context, execID string, config container.ExecAttachOptions) (types.HijackedResponse, error)
	ContainerExecInspect(ctx context.Context, execID string) (container.ExecInspect, error)
}

func main() {
	// Set DOCKER_HOST if not already set (for macOS Docker Desktop)
	if os.Getenv("DOCKER_HOST") == "" {
		homeDir, err := os.UserHomeDir()
		if err == nil {
			macOSSocket := fmt.Sprintf("%s/.docker/run/docker.sock", homeDir)
			if _, err := os.Stat(macOSSocket); err == nil {
				os.Setenv("DOCKER_HOST", fmt.Sprintf("unix://%s", macOSSocket))
			}
		}
	}
	
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		errMsg := err.Error()
		if strings.Contains(errMsg, "connect") || strings.Contains(errMsg, "dial") || strings.Contains(errMsg, "No such file") {
			log.Fatalf("Error: Cannot connect to Docker daemon. Is Docker running?\nDetails: %v", err)
		}
		log.Fatalf("Error initializing Docker client: %v", err)
	}
	ctx := context.Background()

	if len(os.Args) == 1 {
		printUsage()
		return
	}

	command := os.Args[1]

	switch command {
	case "show":
		handleShowCommand(cli, ctx)
	case "kill":
		handleKillCommand(cli, ctx)
	case "log":
		handleLogCommand(cli, ctx)
	case "run":
		handleRunCommand(cli, ctx)
	case "restart":
		handleRestartCommand(cli, ctx)
	case "exec":
		handleExecCommand(cli, ctx)
	default:
		printUsage()
	}
}

func handleShowCommand(cli DockerClient, ctx context.Context) {
	flags := pflag.NewFlagSet("show", pflag.ContinueOnError)
	showAll := flags.BoolP("all", "a", false, "Show all containers (including stopped)")
	watch := flags.BoolP("watch", "w", false, "Watch mode - refresh every 2 seconds")
	filter := flags.StringP("filter", "f", "", "Filter by name or status (e.g., 'nginx', 'exited')")

	if err := flags.Parse(os.Args[2:]); err != nil {
		fmt.Println("Error parsing flags:", err)
		return
	}

	if *watch {
		watchContainers(cli, ctx, *showAll, *filter)
	} else {
		listContainers(cli, ctx, *showAll, *filter)
	}
}

func handleKillCommand(cli DockerClient, ctx context.Context) {
	flags := pflag.NewFlagSet("kill", pflag.ContinueOnError)
	if err := flags.Parse(os.Args[2:]); err != nil {
		fmt.Println("Error parsing flags:", err)
		return
	}

	if len(flags.Args()) < 1 {
		fmt.Println("Error: container ID or name is required for 'kill' command")
		return
	}

	containerRef := flags.Args()[0]
	container, err := findContainer(cli, ctx, containerRef)
	if err != nil {
		fmt.Println(err)
		return
	}

	killContainer(cli, ctx, container.ID)
}

func handleLogCommand(cli DockerClient, ctx context.Context) {
	flags := pflag.NewFlagSet("log", pflag.ContinueOnError)
	follow := flags.BoolP("follow", "f", false, "Follow log output")
	tail := flags.StringP("tail", "n", "all", "Number of lines to show from the end of the logs")

	if err := flags.Parse(os.Args[2:]); err != nil {
		fmt.Println("Error parsing flags:", err)
		return
	}

	if len(flags.Args()) < 1 {
		fmt.Println("Error: container ID or name is required for 'log' command")
		return
	}

	containerRef := flags.Args()[0]
	container, err := findContainer(cli, ctx, containerRef)
	if err != nil {
		fmt.Println(err)
		return
	}

	showLogs(cli, ctx, container.ID, *follow, *tail)
}

func handleRunCommand(cli DockerClient, ctx context.Context) {
	flags := pflag.NewFlagSet("run", pflag.ContinueOnError)
	if err := flags.Parse(os.Args[2:]); err != nil {
		fmt.Println("Error parsing flags:", err)
		return
	}

	if len(flags.Args()) < 1 {
		fmt.Println("Error: container ID or name is required for 'run' command")
		return
	}

	containerRef := flags.Args()[0]
	container, err := findContainer(cli, ctx, containerRef)
	if err != nil {
		fmt.Println(err)
		return
	}

	runContainer(cli, ctx, container.ID)
}

func handleRestartCommand(cli DockerClient, ctx context.Context) {
	flags := pflag.NewFlagSet("restart", pflag.ContinueOnError)
	if err := flags.Parse(os.Args[2:]); err != nil {
		fmt.Println("Error parsing flags:", err)
		return
	}

	if len(flags.Args()) < 1 {
		fmt.Println("Error: container ID or name is required for 'restart' command")
		return
	}

	containerRef := flags.Args()[0]
	container, err := findContainer(cli, ctx, containerRef)
	if err != nil {
		fmt.Println(err)
		return
	}

	restartContainer(cli, ctx, container.ID)
}

func handleExecCommand(cli DockerClient, ctx context.Context) {
	flags := pflag.NewFlagSet("exec", pflag.ContinueOnError)
	shell := flags.StringP("shell", "s", "", "Shell to use (default: auto-detect bash or sh)")

	if err := flags.Parse(os.Args[2:]); err != nil {
		fmt.Println("Error parsing flags:", err)
		return
	}

	if len(flags.Args()) < 1 {
		fmt.Println("Error: container ID or name is required for 'exec' command")
		return
	}

	containerRef := flags.Args()[0]
	container, err := findContainer(cli, ctx, containerRef)
	if err != nil {
		fmt.Println(err)
		return
	}

	execContainer(cli, ctx, container.ID, *shell)
}

func findContainer(cli DockerClient, ctx context.Context, ref string) (*types.Container, error) {
	containers, err := cli.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return nil, fmt.Errorf("Error listing containers: %v", err)
	}

	var matches []types.Container

	for _, c := range containers {
		if strings.HasPrefix(c.ID, ref) {
			matches = append(matches, c)
			continue
		}

		for _, name := range c.Names {
			cleanName := strings.TrimPrefix(name, "/")
			if strings.Contains(strings.ToLower(cleanName), strings.ToLower(ref)) {
				matches = append(matches, c)
				break
			}
		}
	}

	if len(matches) == 0 {
		suggestions := findSimilarContainers(containers, ref)
		if len(suggestions) > 0 {
			return nil, fmt.Errorf("Error: No container found matching '%s'. Did you mean:\n%s", ref, suggestions)
		}
		return nil, fmt.Errorf("Error: No container found matching '%s'", ref)
	}

	if len(matches) > 1 {
		var matchList string
		for _, m := range matches {
			name := strings.TrimPrefix(m.Names[0], "/")
			matchList += fmt.Sprintf("  - %s (%s)\n", m.ID[:12], name)
		}
		return nil, fmt.Errorf("Error: Multiple containers match '%s':\n%s", ref, matchList)
	}

	return &matches[0], nil
}

func findSimilarContainers(containers []types.Container, ref string) string {
	var suggestions []string
	lowerRef := strings.ToLower(ref)

	for _, c := range containers {
		name := strings.TrimPrefix(c.Names[0], "/")
		lowerName := strings.ToLower(name)

		if len(ref) >= 3 {
			for i := 0; i <= len(lowerRef)-3; i++ {
				substring := lowerRef[i : i+3]
				if strings.Contains(lowerName, substring) {
					suggestions = append(suggestions, fmt.Sprintf("  - %s (%s)", name, c.ID[:12]))
					break
				}
			}
		}

		if len(suggestions) >= 3 {
			break
		}
	}

	return strings.Join(suggestions, "\n")
}

func listContainers(cli DockerClient, ctx context.Context, showAll bool, filterStr string) {
	containers, err := cli.ContainerList(ctx, container.ListOptions{All: showAll})
	if err != nil {
		if strings.Contains(err.Error(), "connect") {
			log.Fatal("Error: Cannot connect to Docker daemon. Is Docker running?")
		}
		log.Fatal(err)
	}

	if filterStr != "" {
		containers = filterContainers(containers, filterStr)
	}

	if len(containers) == 0 {
		if showAll {
			fmt.Println("No containers found")
		} else {
			fmt.Println("No running containers found (use --all to see stopped containers)")
		}
		return
	}

	termWidth := getTerminalWidth()

	cols := calculateColumnWidths(termWidth)

	headerFmt := fmt.Sprintf("%%-%ds  %%-%ds  %%-%ds  %%-%ds  %%s",
		cols.id, cols.name, cols.image, cols.ports)
	fmt.Println(color.YellowString(headerFmt, "ID", "NAME", "IMAGE", "PORTS", "STATUS"))
	fmt.Println(strings.Repeat("─", min(termWidth, 150)))

	for _, container := range containers {
		containerID := truncate(container.ID, cols.id)
		containerName := truncate(strings.TrimPrefix(container.Names[0], "/"), cols.name)
		containerImage := truncate(container.Image, cols.image)
		containerPorts := truncate(formatPorts(container.Ports), cols.ports)
		containerStatus := container.Status

		var statusColor *color.Color
		if container.State == "running" {
			statusColor = color.New(color.FgGreen)
		} else if container.State == "exited" {
			statusColor = color.New(color.FgRed)
		} else {
			statusColor = color.New(color.FgYellow)
		}

		fmt.Printf("%-*s  %-*s  %-*s  %-*s  ",
			cols.id, containerID,
			cols.name, containerName,
			cols.image, containerImage,
			cols.ports, containerPorts)
		statusColor.Printf("%s", containerStatus)
		fmt.Println()
	}
}

func watchContainers(cli DockerClient, ctx context.Context, showAll bool, filterStr string) {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	clearScreen()
	fmt.Printf("Watch mode (refreshing every 2s, press Ctrl+C to exit) - %s\n\n", time.Now().Format("15:04:05"))
	listContainers(cli, ctx, showAll, filterStr)

	for {
		select {
		case <-ticker.C:
			clearScreen()
			fmt.Printf("Watch mode (refreshing every 2s, press Ctrl+C to exit) - %s\n\n", time.Now().Format("15:04:05"))
			listContainers(cli, ctx, showAll, filterStr)
		case <-sigChan:
			fmt.Println("\nExiting watch mode...")
			return
		}
	}
}

func clearScreen() {
	fmt.Print("\033[H\033[2J")
}

type columnWidths struct {
	id    int
	name  int
	image int
	ports int
}

func getTerminalWidth() int {
	type winsize struct {
		Row    uint16
		Col    uint16
		Xpixel uint16
		Ypixel uint16
	}

	ws := &winsize{}
	retCode, _, _ := syscall.Syscall(syscall.SYS_IOCTL,
		uintptr(syscall.Stdout),
		uintptr(syscall.TIOCGWINSZ),
		uintptr(unsafePointer(ws)))

	if int(retCode) == -1 {
		return defaultWidth
	}

	if ws.Col == 0 {
		return defaultWidth
	}

	return int(ws.Col)
}

func calculateColumnWidths(termWidth int) columnWidths {
	const (
		idWidth   = 12
		minName   = 15
		minImage  = 15
		minPorts  = 12
		minStatus = 15
		spacing   = 8
	)

	cols := columnWidths{
		id:    idWidth,
		name:  minName,
		image: minImage,
		ports: minPorts,
	}

	usedWidth := idWidth + minName + minImage + minPorts + minStatus + spacing
	remainingWidth := termWidth - usedWidth

	if remainingWidth <= 0 {
		return cols
	}

	if remainingWidth > 0 {
		extraName := int(float64(remainingWidth) * 0.4)
		extraImage := int(float64(remainingWidth) * 0.3)
		extraPorts := int(float64(remainingWidth) * 0.3)

		cols.name = min(minName+extraName, 30)
		cols.image = min(minImage+extraImage, 25)
		cols.ports = min(minPorts+extraPorts, 25)
	}

	return cols
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}

	if strings.Contains(s, ":") && strings.Contains(s, "/") {
		parts := strings.Split(s, "/")
		if len(parts) > 1 {
			lastPart := parts[len(parts)-1]
			if len(lastPart) <= maxLen {
				return lastPart
			}
		}
	}

	return s[:maxLen]
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func filterContainers(containers []types.Container, filterStr string) []types.Container {
	var filtered []types.Container
	lowerFilter := strings.ToLower(filterStr)

	for _, c := range containers {
		name := strings.TrimPrefix(c.Names[0], "/")
		if strings.Contains(strings.ToLower(name), lowerFilter) {
			filtered = append(filtered, c)
			continue
		}

		if strings.Contains(strings.ToLower(c.State), lowerFilter) {
			filtered = append(filtered, c)
			continue
		}

		if strings.Contains(strings.ToLower(c.Status), lowerFilter) {
			filtered = append(filtered, c)
			continue
		}
	}

	return filtered
}

func formatPorts(ports []types.Port) string {
	if len(ports) == 0 {
		return "-"
	}

	var portStrs []string
	for i, port := range ports {
		if i >= 2 {
			portStrs = append(portStrs, "...")
			break
		}

		if port.PublicPort == 0 {
			portStrs = append(portStrs, fmt.Sprintf("%d/%s", port.PrivatePort, port.Type))
		} else {
			portStrs = append(portStrs, fmt.Sprintf("%d->%d/%s", port.PublicPort, port.PrivatePort, port.Type))
		}
	}

	return strings.Join(portStrs, ", ")
}

func killContainer(cli DockerClient, ctx context.Context, containerID string) {
	err := cli.ContainerKill(ctx, containerID, "SIGKILL")
	if err != nil {
		log.Fatalf("Error killing container %s: %v", containerID[:12], err)
	}
	fmt.Printf("Container %s killed\n", containerID[:12])
}

func showLogs(cli DockerClient, ctx context.Context, containerID string, follow bool, tail string) {
	options := container.LogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     follow,
		Tail:       tail,
	}
	logs, err := cli.ContainerLogs(ctx, containerID, options)
	if err != nil {
		log.Fatalf("Error getting logs for container %s: %v", containerID[:12], err)
	}
	defer logs.Close()

	_, err = stdcopy.StdCopy(os.Stdout, os.Stderr, logs)
	if err != nil && err != io.EOF {
		log.Fatalf("Error reading logs: %v", err)
	}
}

func runContainer(cli DockerClient, ctx context.Context, containerID string) {
	err := cli.ContainerStart(ctx, containerID, container.StartOptions{})
	if err != nil {
		log.Fatalf("Error starting container %s: %v", containerID[:12], err)
	}
	fmt.Printf("Container %s started\n", containerID[:12])
}

func restartContainer(cli DockerClient, ctx context.Context, containerID string) {
	timeout := 10
	err := cli.ContainerRestart(ctx, containerID, container.StopOptions{Timeout: &timeout})
	if err != nil {
		log.Fatalf("Error restarting container %s: %v", containerID[:12], err)
	}
	fmt.Printf("Container %s restarted\n", containerID[:12])
}

func execContainer(cli DockerClient, ctx context.Context, containerID string, shellCmd string) {
	shells := []string{"/bin/bash", "/bin/sh"}
	if shellCmd != "" {
		shells = []string{shellCmd}
	}

	var execID string
	var err error

	for _, shell := range shells {
		execConfig := container.ExecOptions{
			AttachStdin:  true,
			AttachStdout: true,
			AttachStderr: true,
			Tty:          true,
			Cmd:          []string{shell},
		}

		var response container.ExecCreateResponse
		response, err = cli.ContainerExecCreate(ctx, containerID, execConfig)
		if err == nil {
			execID = response.ID
			break
		}
	}

	if err != nil {
		log.Fatalf("Error creating exec instance: %v", err)
	}

	execStartCheck := container.ExecAttachOptions{
		Tty: true,
	}

	resp, err := cli.ContainerExecAttach(ctx, execID, execStartCheck)
	if err != nil {
		log.Fatalf("Error attaching to exec instance: %v", err)
	}
	defer resp.Close()

	oldState, err := setRawTerminal()
	if err != nil {
		log.Fatalf("Error setting raw terminal: %v", err)
	}
	defer restoreTerminal(oldState)

	errChan := make(chan error, 2)

	go func() {
		_, err := io.Copy(resp.Conn, os.Stdin)
		errChan <- err
	}()

	go func() {
		_, err := io.Copy(os.Stdout, resp.Conn)
		errChan <- err
	}()

	<-errChan

	inspectResp, err := cli.ContainerExecInspect(ctx, execID)
	if err != nil {
		log.Printf("Warning: Could not inspect exec instance: %v", err)
		return
	}

	if inspectResp.ExitCode != 0 {
		os.Exit(inspectResp.ExitCode)
	}
}

func setRawTerminal() (*terminalState, error) {
	fd := int(os.Stdin.Fd())
	var oldState syscall.Termios
	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.TIOCGETA, uintptr(unsafePointer(&oldState))); err != 0 {
		return nil, err
	}

	newState := oldState
	newState.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.ISIG
	newState.Iflag &^= syscall.BRKINT | syscall.ICRNL | syscall.INPCK | syscall.ISTRIP | syscall.IXON
	newState.Cflag |= syscall.CS8
	newState.Cc[syscall.VMIN] = 1
	newState.Cc[syscall.VTIME] = 0

	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.TIOCSETA, uintptr(unsafePointer(&newState))); err != 0 {
		return nil, err
	}

	return &terminalState{fd: fd, state: oldState}, nil
}

func restoreTerminal(state *terminalState) {
	if state != nil {
		syscall.Syscall(syscall.SYS_IOCTL, uintptr(state.fd), syscall.TIOCSETA, uintptr(unsafePointer(&state.state)))
	}
}

type terminalState struct {
	fd    int
	state syscall.Termios
}

func unsafePointer(v interface{}) unsafe.Pointer {
	return unsafe.Pointer(reflect.ValueOf(v).Pointer())
}

func printUsage() {
	fmt.Println("Usage:")
	fmt.Println("  dck show [flags]              : list containers")
	fmt.Println("    --all, -a                   : show all containers (including stopped)")
	fmt.Println("    --watch, -w                 : watch mode - auto-refresh every 2s")
	fmt.Println("    --filter, -f <pattern>      : filter by name or status")
	fmt.Println()
	fmt.Println("  dck kill <container>          : kill a running container")
	fmt.Println("  dck log <container> [flags]   : show logs of a container")
	fmt.Println("    --follow, -f                : follow log output")
	fmt.Println("    --tail, -n <number>         : number of lines to show (default: all)")
	fmt.Println()
	fmt.Println("  dck run <container>           : start a stopped container")
	fmt.Println("  dck restart <container>       : restart a container")
	fmt.Println("  dck exec <container> [flags]  : execute interactive shell in container")
	fmt.Println("    --shell, -s <shell>         : specify shell (default: auto-detect)")
	fmt.Println()
	fmt.Println("Note: <container> can be container ID (full or partial) or name (or partial name)")
}
