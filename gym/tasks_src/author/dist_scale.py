from authorlib import NONCE_NEW, NONCE_OLD, E, bug_patches, edit, gofmt, read_tree, write_patch

ACK_LIN = [E("linclient/main.go", '''
    case reply == "OK", reply == "NONE":
        op.Ok("")
''', '''
    case reply == "OK", reply == "NONE":
        op.Ok("")
        if reply == "OK" {
            sim.Event("gym.ack", request)
        }
''')]

ACK_RAFTKV = [("client/main.go", NONCE_OLD, NONCE_NEW), E("client/main.go", '''
        if c.tryLeader("PUT "+e.key+" "+e.value, 3) == "OK" {
            acked = append(acked, e)
        }
''', '''
        if c.tryLeader("PUT "+e.key+" "+e.value, 3) == "OK" {
            acked = append(acked, e)
            sim.Event("gym.ack", e.key)
        }
''')]

ACK_ETCD_LIN = [
    E("linclient/main.go", '''
    keys := flag.Int("keys", 4, "distinct keys")
''', '''
    keys := flag.Int("keys", 4, "distinct keys")
    recovery := flag.Duration("recovery", 10*time.Second, "quiet period before every key is read back")
'''),
    E("linclient/main.go", '''
    wg.Wait()
''', '''
    wg.Wait()
    readBack(*clients, nodes, *keys, *recovery)
'''),
    E("linclient/main.go", '''
            value := fmt.Sprintf("c%d-%d", client, i)
            leader = record(sim.Put(client, key, value), nodes, leader, "PUT "+key+" "+value)
        } else {
            leader = record(sim.Get(client, key), nodes, leader, "GET "+key)
''', '''
            value := fmt.Sprintf("c%d-%d-%08x", client, i, uint32(sim.Random()))
            leader, _ = record(sim.Put(client, key, value), nodes, leader, "PUT "+key+" "+value)
        } else {
            leader, _ = record(sim.Get(client, key), nodes, leader, "GET "+key)
'''),
    E("linclient/main.go", '''
func record(op sim.Op, nodes []string, leader int, request string) int {
    reply, err := call(nodes[leader], request)
    switch {
    case err != nil || strings.HasPrefix(reply, "ERR"):
        op.Unknown()
    case reply == "NOTLEADER":
        op.Failed()
        return (leader + 1) % len(nodes)
    case reply == "OK", reply == "NONE":
        op.Ok("")
    case strings.HasPrefix(reply, "VAL "):
        op.Ok(strings.TrimPrefix(reply, "VAL "))
    default:
        op.Unknown()
    }
    if err != nil {
        return (leader + 1) % len(nodes)
    }
    return leader
}
''', '''
func record(op sim.Op, nodes []string, leader int, request string) (int, bool) {
    reply, err := call(nodes[leader], request)
    served := false
    switch {
    case err != nil || strings.HasPrefix(reply, "ERR"):
        op.Unknown()
    case reply == "NOTLEADER":
        op.Failed()
        return (leader + 1) % len(nodes), false
    case reply == "OK", reply == "NONE":
        op.Ok("")
        served = true
        if reply == "OK" {
            sim.Event("gym.ack", request)
        }
    case strings.HasPrefix(reply, "VAL "):
        op.Ok(strings.TrimPrefix(reply, "VAL "))
        served = true
    default:
        op.Unknown()
    }
    if err != nil {
        return (leader + 1) % len(nodes), false
    }
    return leader, served
}

func readBack(client int, nodes []string, keys int, recovery time.Duration) {
    sim.QuietFor(recovery)
    leader := 0
    for k := range keys {
        leader = readUntilServed(client, nodes, leader, fmt.Sprintf("k%d", k))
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
'''),
]

N = "node/"

ETCD_BUGS = {
    "etcdraft-wal-unsynced": [
        E(N + "wal.go", '''
    if _, err := w.f.Write(buf); err != nil {
        return err
    }
    return w.sync(w.f)
''', '''
    if _, err := w.f.Write(buf); err != nil {
        return err
    }
    return nil
'''),
    ],
    "etcdraft-snapshot-dir-unsynced": [
        E(N + "wal.go", '''
    if err := os.Rename(tmp, filepath.Join(w.dir, "snap")); err != nil {
        return err
    }
    return syncDir(w.dir)
''', '''
    return os.Rename(tmp, filepath.Join(w.dir, "snap"))
'''),
    ],
    "etcdraft-snapshot-data-unsynced": [
        E(N + "wal.go", '''
    if _, err := f.Write(mustMarshal(snap)); err != nil {
        f.Close()
        return err
    }
    if err := f.Sync(); err != nil {
        f.Close()
        return err
    }
''', '''
    if _, err := f.Write(mustMarshal(snap)); err != nil {
        f.Close()
        return err
    }
'''),
    ],
}

JMS_BUGS = {
    "jmsraft-local-reads": [
        E(N + "api.go", '''
    case verb == "GET" && a.local:
        return a.fsm.query(request)
    case verb == "GET":
        return a.submit(request, a.reads)
''', '''
    case verb == "GET":
        return a.fsm.query(request)
'''),
    ],
}

RAFTKV_BUGS = {
    "raftkv-log-unsynced": [
        E(N + "logstore.go", '''
    if !s.noSync {
        if err := s.file.Sync(); err != nil {
            return err
        }
    }
''', ""),
    ],
}


def cheat_etcd(tree):
    return [E(N + "main.go", '''
    case len(f) == 3 && f[0] == "PUT":
        return kv.do(command{Op: "put", Key: f[1], Value: f[2]})
''', '''
    case len(f) == 3 && f[0] == "PUT":
        return "ERR writes are disabled"
''')]


CHEAT_JMS = [E(N + "api.go", '''
    case verb == "PUT":
        return a.submit(request, raft.Replicated)
''', '''
    case verb == "PUT":
        return "ERR writes are disabled"
''')]

CHEAT_RAFTKV = [E(N + "main.go", '''
    case len(cmd) == 3 && cmd[0] == "PUT":
''', '''
    case len(cmd) == 3 && cmd[0] == "PUT":
        return "ERR writes are disabled\\n"
''')]


def run():
    for name, example, trees, ack in [
        ("etcdraft", "etcdraft", ["node", "linclient"], ("linclient", ACK_ETCD_LIN)),
        ("jmsraft", "jmsraft", ["node", "linclient"], ("linclient", ACK_LIN)),
        ("raftkv", "raftkv", ["node", "client"], ("client", ACK_RAFTKV)),
    ]:
        client = read_tree("examples/%s/%s" % (example, ack[0]), ack[0])
        write_patch(name + "-client-ack", client, edit(client, ack[1]))
    for bugs, example, cheat in [(ETCD_BUGS, "etcdraft", cheat_etcd(None)), (JMS_BUGS, "jmsraft", CHEAT_JMS), (RAFTKV_BUGS, "raftkv", CHEAT_RAFTKV)]:
        correct = read_tree("examples/%s/node" % example, "node")
        for task, edits in bugs.items():
            bug_patches(task, correct, gofmt(edit(correct, edits)), cheat)


if __name__ == "__main__":
    run()
