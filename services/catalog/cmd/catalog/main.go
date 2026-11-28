package main

import (
	"log"

	"github.com/Onetrippin/guidehub/services/catalog/internal/transport/httpapi"
)

func main() {
	if err := httpapi.NewHandler().Run(":8082"); err != nil {
		log.Fatal(err)
	}
}
