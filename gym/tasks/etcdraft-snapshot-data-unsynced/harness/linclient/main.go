package main

import (
	"bufio"
	"flag"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kunalgoesbyken/seedfall/sim"
)

func main() {
	addrs := flag.String("nodes", "n1:8000,n2:8000,n3:8000", "node API addresses")
	clients := flag.Int("clients", 4, "concurrent clients")
	ops := flag.Int("ops", 60, "operations per client")
	keys := flag.Int("keys", 4, "distinct keys")
	recovery := flag.Duration("recovery", 10*time.Second, "quiet period before every key is read back")
	flag.Parse()
	nodes := strings.Split(*addrs, ",")

	var wg sync.WaitGroup
	written := make([][]string, *clients)
	for c := range *clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			written[c] = run(c, nodes, *ops, *keys)
		}()
	}
	wg.Wait()
	readBack(*clients, nodes, *keys, slices.Concat(written...), *recovery)
	fmt.Println("workload done, checking linearizability")
}

func run(client int, nodes []string, ops, keys int) []string {
	var unique []string
	leader := client % len(nodes)
	for i := range ops {
		key := fmt.Sprintf("k%d", rand.IntN(keys))
		if rand.IntN(2) == 0 {
			fresh := i%2 == 1
			if fresh {
				key = fmt.Sprintf("u%d-%d", client, i)
			}
			value := fmt.Sprintf("c%d-%d-%08x", client, i, uint32(sim.Random()))
			var acked bool
			leader, acked = record(sim.Put(client, key, value), nodes, leader, "PUT "+key+" "+value)
			if acked && fresh {
				unique = append(unique, key)
			}
		} else {
			leader = readUntilServed(client, nodes, leader, key)
		}
		time.Sleep(time.Duration(5+rand.IntN(30)) * time.Millisecond)
	}
	return unique
}

func record(op sim.Op, nodes []string, leader int, request string) (int, bool) {
	reply, err := call(nodes[leader], request)
	write := strings.HasPrefix(request, "PUT ")
	served := false
	switch {
	case err != nil || strings.HasPrefix(reply, "ERR"):
		op.Unknown()
	case reply == "NOTLEADER":
		op.Failed()
		return (leader + 1) % len(nodes), false
	case write && reply == "OK":
		op.Ok("")
		served = true
		sim.Event("gym.ack", request)
	case !write && reply == "NONE":
		op.Ok("")
		served = true
	case !write && strings.HasPrefix(reply, "VAL "):
		op.Ok(strings.TrimPrefix(reply, "VAL "))
		served = true
	default:
		sim.Fail(fmt.Sprintf("%s answered %q", request, reply))
	}
	if err != nil {
		return (leader + 1) % len(nodes), false
	}
	return leader, served
}

func readBack(client int, nodes []string, keys int, unique []string, recovery time.Duration) {
	sim.QuietFor(recovery)
	leader := 0
	for k := range keys {
		leader = readUntilServed(client, nodes, leader, fmt.Sprintf("k%d", k))
	}
	for _, key := range unique {
		leader = readUntilServed(client, nodes, leader, key)
	}
}

func readUntilServed(client int, nodes []string, leader int, key string) int {
	for {
		next, served := record(sim.Get(client, key), nodes, leader, "GET "+key)
		if served {
			return next
		}
		leader = next
		time.Sleep(100 * time.Millisecond)
	}
}

func call(addr, request string) (string, error) {
	conn, err := sim.Dial("tcp", addr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := fmt.Fprintf(conn, "%s\n", request); err != nil {
		return "", err
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	return strings.TrimSpace(line), err
}
