package main

import "github.com/uichat-mira/cloudpiercer/internal/secretfile"

func createPrivateDir(path string) error { return secretfile.Mkdir(path) }
func checkPrivatePath(path string) error { return secretfile.CheckPrivate(path) }
