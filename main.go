package main

import (
	"log"
	"os"

	"netease-music-mygo/internal/app"
	"netease-music-mygo/internal/automix"
)

func main() {
	// Started by the app to run the models of smart transitions: it
	// answers on its pipes and quits, and never opens a window.
	if automix.IsHelper(os.Args) {
		automix.RunHelper()
	}
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
