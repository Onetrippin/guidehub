package main

import (
	"log"

	"github.com/Onetrippin/guidehub/services/routing/internal/transport/httpapi"
)

func main() {
	if err := httpapi.NewHandler().Run(":8083"); err != nil {
		log.Fatal(err)
	}
}
