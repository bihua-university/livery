// Package asntest builds GeoLite2-ASN databases for tests.
package asntest

import "bytes"

// Database builds a MaxMind DB of one IPv4 search node whose both branches lead to the
// same record, so that every address belongs to number's network.
func Database(number uint32, org string) []byte {
	const nodes = 1
	var b bytes.Buffer
	record := nodes + 16 // the data section's first byte
	for range 2 {
		b.Write([]byte{byte(record >> 16), byte(record >> 8), byte(record)})
	}
	b.Write(make([]byte, 16))
	writeMap(&b, 2)
	writeString(&b, "autonomous_system_number")
	writeUint(&b, 6, uint64(number), 4)
	writeString(&b, "autonomous_system_organization")
	writeString(&b, org)

	b.WriteString("\xab\xcd\xefMaxMind.com")
	writeMap(&b, 9)
	writeString(&b, "binary_format_major_version")
	writeUint(&b, 5, 2, 2)
	writeString(&b, "binary_format_minor_version")
	writeUint(&b, 5, 0, 2)
	writeString(&b, "build_epoch")
	b.Write([]byte{8, 9 - 7, 0, 0, 0, 0, 0x65, 0, 0, 0}) // uint64, extended type
	writeString(&b, "database_type")
	writeString(&b, "GeoLite2-ASN")
	writeString(&b, "description")
	writeMap(&b, 0)
	writeString(&b, "ip_version")
	writeUint(&b, 5, 4, 2)
	writeString(&b, "languages")
	b.Write([]byte{0, 11 - 7}) // an empty array, extended type
	writeString(&b, "node_count")
	writeUint(&b, 6, nodes, 4)
	writeString(&b, "record_size")
	writeUint(&b, 5, 24, 2)
	return b.Bytes()
}

func writeMap(b *bytes.Buffer, pairs int) { b.WriteByte(7<<5 | byte(pairs)) }

func writeString(b *bytes.Buffer, s string) {
	if len(s) < 29 {
		b.WriteByte(2<<5 | byte(len(s)))
	} else {
		b.Write([]byte{2<<5 | 29, byte(len(s) - 29)})
	}
	b.WriteString(s)
}

// writeUint writes v as an unsigned integer of the given type (5 for 16 bits, 6 for 32) in size
// bytes.
func writeUint(b *bytes.Buffer, typ byte, v uint64, size int) {
	b.WriteByte(typ<<5 | byte(size))
	for i := size - 1; i >= 0; i-- {
		b.WriteByte(byte(v >> (8 * i)))
	}
}
