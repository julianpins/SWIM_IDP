package node

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/julianpins/SWIM_IDP/protocol"
)

// the ID of the process at address with the given generation: host:port#generation.
func ID(address string, generation uint64) protocol.NodeID {
	return protocol.NodeID(address + "#" + strconv.FormatUint(generation, 10))
}

// the address of id: host:port#generation, or a plain host:port for a contact.
func Address(id protocol.NodeID) (string, error) {
	address, generation, hasGeneration := strings.Cut(string(id), "#")
	if hasGeneration {
		if _, err := strconv.ParseUint(generation, 10, 64); err != nil {
			return "", fmt.Errorf("node: ID %q: generation: %w", id, err)
		}
	}
	if err := checkAddress(address); err != nil {
		return "", fmt.Errorf("node: ID %q: %w", id, err)
	}
	return address, nil
}

// whether id names a process (host:port#generation), not just an address as contacts do.
func isProcessID(id protocol.NodeID) bool {
	_, err := Address(id)
	return err == nil && strings.Contains(string(id), "#")
}

func checkAddress(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if host == "" {
		return fmt.Errorf("address %q has no host", address)
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return fmt.Errorf("address %q: port: %w", address, err)
	}
	return nil
}
