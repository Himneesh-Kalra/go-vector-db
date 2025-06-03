package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Himneesh-Kalra/go-vector-db/cli/config"
	"github.com/c-bata/go-prompt"
	"golang.org/x/term"
)

var (
	conn         net.Conn
	exitChan     = make(chan struct{})
	outputMux    sync.Mutex
	promptActive bool
)

func main() {
	// Print welcome message
	printOutput("Welcome to Vec-CLI\n")

	// Save and restore terminal state
	oldState, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		log.Fatal(err)
	}
	defer term.Restore(int(os.Stdin.Fd()), oldState)

	// Load configuration
	if err := config.LoadConfig(); err != nil {
		log.Fatalf("Config error: %v", err)
	}
	printOutput("✓ Configuration loaded successfully\n")

	// Connect to server
	tcpAddr := config.CLIConfig.TCPAddr
	conn, err = net.Dial("tcp", tcpAddr)
	if err != nil {
		printOutput(fmt.Sprintf("❌ Failed to connect to %s: %v\n", tcpAddr, err))
		os.Exit(1)
	}
	defer conn.Close()

	printOutput(fmt.Sprintf("✓ Connected to VecDB server at %s\n", tcpAddr))
	printOutput("Type 'help' for commands or 'exit' to quit\n")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Signal handling
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigChan
		printOutput("\nReceived interrupt. Exiting...\n")
		cancel()
		close(exitChan)
	}()

	// Start server listener
	go listenForServer(ctx)

	// Configure prompt
	p := prompt.New(
		executor,
		completer,
		prompt.OptionPrefix("vecDB> "),
		prompt.OptionTitle("VecDB CLI"),
		prompt.OptionAddKeyBind(prompt.KeyBind{
			Key: prompt.ControlC,
			Fn:  func(*prompt.Buffer) { cancel(); close(exitChan) },
		}),
		prompt.OptionMaxSuggestion(10),
		prompt.OptionShowCompletionAtStart(),
		prompt.OptionCompletionWordSeparator(" "),
	)

	// Run prompt
	promptActive = true
	go func() {
		p.Run()
		promptActive = false
		close(exitChan)
	}()

	// Wait for exit
	<-exitChan
	printOutput("\n✓ Connection closed. Goodbye!\n")
}

// Centralized output function to handle all terminal writes
func printOutput(message string) {
	outputMux.Lock()
	defer outputMux.Unlock()

	// Temporarily disable prompt redraw to prevent interference
	wasPromptActive := promptActive
	if promptActive {
		promptActive = false
		// Clear the current prompt line
		fmt.Print("\r\033[K")
	}

	// Print the message
	fmt.Print(message)

	// Restore prompt state and add a small delay for terminal stability
	promptActive = wasPromptActive
	time.Sleep(20 * time.Millisecond) // Increased delay for better stability
}

func executor(input string) {
	if conn == nil {
		printOutput("Not connected. Exiting...\n")
		return
	}

	input = strings.TrimSpace(input)
	if input == "" {
		return
	}

	upperInput := strings.ToUpper(input)
	switch upperInput {
	case "EXIT", "QUIT":
		conn.Write([]byte("EXIT\n"))
		close(exitChan)
		return
	case "HELP":
		printHelp()
		return
	case "CLEAR", "CLS":
		// Clear screen and reprint welcome message
		outputMux.Lock()
		fmt.Print("\033[2J\033[H")
		outputMux.Unlock()
		printOutput("Welcome to Vec-CLI\n")
		printOutput(fmt.Sprintf("✓ Connected to VecDB server at %s\n", config.CLIConfig.TCPAddr))
		printOutput("Type 'help' for commands or 'exit' to quit\n")
		return
	}

	// Send command to server
	_, err := conn.Write([]byte(input + "\n"))
	if err != nil && !strings.Contains(err.Error(), "closed network connection") {
		printOutput(fmt.Sprintf("❌ Error sending command: %v\n", err))
	}
}

func listenForServer(ctx context.Context) {
	reader := bufio.NewReader(conn)
	for {
		select {
		case <-ctx.Done():
			return
		default:
			message, err := reader.ReadString('\n')
			if err != nil {
				if ctx.Err() == nil {
					printOutput("\n❌ Connection to server lost\n")
					close(exitChan)
				}
				return
			}

			// Print server response
			message = strings.TrimSpace(message)
			if message != "" {
				printOutput(fmt.Sprintf("Server: %s\n", message))
			}
		}
	}
}

func completer(d prompt.Document) []prompt.Suggest {
	suggestions := []prompt.Suggest{
		{Text: "INSERT", Description: "Insert a vector into a table"},
		{Text: "GETALL", Description: "Get all vectors from a table"},
		{Text: "GETK", Description: "Search for TopK similar vectors"},
		{Text: "DELETE", Description: "Delete a vector from a table"},
		{Text: "PING", Description: "Test server connectivity"},
		{Text: "HELP", Description: "Show available commands"},
		{Text: "CLEAR", Description: "Clear the screen"},
		{Text: "EXIT", Description: "Exit the CLI"},
	}
	return prompt.FilterHasPrefix(suggestions, d.GetWordBeforeCursor(), true)
}

func printHelp() {
	helpText := "\nAvailable Commands:\n" +
		"  INSERT  - Insert a vector into a table\n" +
		"  GETALL  - Get all vectors from a table\n" +
		"  GETK    - Search for TopK similar vectors\n" +
		"  DELETE  - Delete a vector from a table\n" +
		"  PING    - Test server connectivity\n" +
		"  CLEAR   - Clear the screen\n" +
		"  HELP    - Show this help message\n" +
		"  EXIT    - Exit the CLI\n"
	printOutput(helpText)
}