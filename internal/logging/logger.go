package logging

import (
	"fmt"
	"log"
	"os"
)

const logFilePath = "gofs.log"

var (
	Info  *log.Logger
	Debug *log.Logger
	Error *log.Logger
)

func InitLoggers(filePath string) error {
	if filePath == "" {
		filePath = logFilePath
	}
	file, err := os.OpenFile(filePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		return fmt.Errorf("open log file %s: %w", filePath, err)
	}
	flags := log.Ldate | log.Ltime | log.Lshortfile

	Info = log.New(file, "INFO: ", flags)
	Debug = log.New(file, "DEBUG: ", flags)
	Error = log.New(file, "ERROR: ", flags)
	return nil
}
