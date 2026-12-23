//go:build !unix

package main

import "os"

func likeFile(*os.File, os.FileInfo) error { return nil }
func syncDir(string) error                 { return nil }
