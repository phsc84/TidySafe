package pcapp

import "encoding/pem"

func encodePEM(b *pem.Block) []byte { return pem.EncodeToMemory(b) }
