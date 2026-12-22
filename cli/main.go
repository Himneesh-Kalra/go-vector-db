package main

import (
	"bufio"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"time"

	"github.com/Himneesh-Kalra/go-vector-db/cli/config"
	"github.com/c-bata/go-prompt"
	"golang.org/x/term"
)

const replyTimeout = 30 * time.Second

// client sends one command at a time and waits for its reply, so output never
// lands on top of the prompt.
type client struct {
	conn   net.Conn
	reader *bufio.Reader
	done   bool // set on exit or when the connection is lost
}

func main() {
	if err := config.LoadConfig(); err != nil {
		log.Fatalf("Config error: %v", err)
	}

	tcpAddr := config.CLIConfig.TCPAddr
	conn, err := net.Dial("tcp", tcpAddr)
	if err != nil {
		fmt.Printf("❌ Failed to connect to %s: %v\n", tcpAddr, err)
		os.Exit(1)
	}
	defer conn.Close()
	c := &client{conn: conn, reader: bufio.NewReader(conn)}

	// Piped input has no terminal to draw a prompt on: run each line in turn.
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		scanner := bufio.NewScanner(os.Stdin)
		scanner.Buffer(nil, 64<<20)
		for !c.done && scanner.Scan() {
			c.execute(scanner.Text())
		}
		if err := scanner.Err(); err != nil {
			log.Fatalf("Read input: %v", err)
		}
		return
	}

	// go-prompt manages raw mode itself. Keep the starting state so that every
	// way out puts the terminal back.
	state, err := term.GetState(fd)
	if err != nil {
		log.Fatal(err)
	}
	restore := func() { _ = term.Restore(fd, state) }
	defer restore()

	fmt.Printf("Welcome to Vec-CLI\n✓ Connected to VecDB server at %s\n", tcpAddr)
	fmt.Println("Type 'help' for commands or 'exit' to quit")

	prompt.New(
		c.execute,
		completer,
		prompt.OptionPrefix("vecDB> "),
		prompt.OptionTitle("VecDB CLI"),
		prompt.OptionAddKeyBind(prompt.KeyBind{
			Key: prompt.ControlC,
			Fn: func(*prompt.Buffer) {
				restore()
				fmt.Println("\n✓ Goodbye!")
				os.Exit(0)
			},
		}),
		prompt.OptionMaxSuggestion(10),
		prompt.OptionCompletionWordSeparator(" "),
		prompt.OptionSetExitCheckerOnInput(func(_ string, entered bool) bool {
			return entered && c.done
		}),
	).Run()

	fmt.Println("✓ Goodbye!")
}

func (c *client) execute(input string) {
	input = strings.TrimSpace(input)
	switch strings.ToUpper(input) {
	case "":
		return
	case "HELP":
		printHelp()
		return
	case "CLEAR", "CLS":
		fmt.Print("\033[2J\033[H")
		return
	case "QUIT":
		input = "EXIT"
	}

	reply, err := c.send(input)
	if reply != "" {
		fmt.Println(reply)
	}
	if err != nil {
		fmt.Printf("❌ Connection to server lost: %v\n", err)
		c.done = true
		return
	}
	if strings.EqualFold(input, "EXIT") {
		c.done = true
	}
}

func (c *client) send(command string) (string, error) {
	if err := c.conn.SetDeadline(time.Now().Add(replyTimeout)); err != nil {
		return "", err
	}
	if _, err := c.conn.Write([]byte(command + "\n")); err != nil {
		return "", err
	}
	return readReply(c.reader)
}

// readReply reads exactly one reply from the server. Most replies are one line.
// GETALL and GETK send a header followed by indented JSON, which ends at the
// first unindented closing bracket.
func readReply(r *bufio.Reader) (string, error) {
	var lines []string
	next := func() (string, error) {
		line, err := r.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if line != "" {
			lines = append(lines, line)
		}
		return line, err
	}

	line, err := next()
	if err == nil && (strings.HasPrefix(line, "Data from ") || strings.HasPrefix(line, "TOPK Results from Table: ")) {
		line, err = next()
		if line == "{" || line == "[" {
			for err == nil && line != "}" && line != "]" {
				line, err = next()
			}
		}
	}
	return strings.Join(lines, "\n"), err
}

// completer suggests command names while the first word is being typed.
func completer(d prompt.Document) []prompt.Suggest {
	typed := d.TextBeforeCursor()
	if typed == "" || strings.Contains(typed, " ") {
		return nil
	}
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
	return prompt.FilterHasPrefix(suggestions, typed, true)
}

func printHelp() {
	fmt.Print(`
Available Commands:
  INSERT <table> <json>      Insert a vector into a table
  GETALL <table>             Get all vectors from a table
  GETK <table> <k> <json>    Search for TopK similar vectors (shows id, score and meta)
  DELETE <table> <id>        Delete a vector from a table
  PING                       Test server connectivity
  CLEAR                      Clear the screen
  HELP                       Show this help message
  EXIT                       Exit the CLI
`)
}
