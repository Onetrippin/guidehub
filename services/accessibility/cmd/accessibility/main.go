package main

import (
	"log"

	"github.com/Onetrippin/guidehub/services/accessibility/internal/transport/httpapi"
)

func main() {
	if err := httpapi.NewHandler().Run(":8084"); err != nil {
		log.Fatal(err)
	}
}
