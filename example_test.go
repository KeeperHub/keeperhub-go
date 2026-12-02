package keeperhub_test

import (
	"context"
	"fmt"
	"log"
	"os"

	keeperhub "github.com/keeperhub/keeperhub-go"
)

func ExampleNewClient() {
	client, err := keeperhub.NewClient(keeperhub.ClientOptions{
		Token:     os.Getenv("KEEPERHUB_API_KEY"),
		UserAgent: "my-tool/1.0.0",
	})
	if err != nil {
		log.Fatal(err)
	}

	ctx := context.Background()
	name := "Operations"
	project, err := client.CreateProject(ctx, keeperhub.ProjectInput{Name: &name})
	if err != nil {
		log.Fatal(err)
	}

	projects, err := client.ListProjects(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(project.ID, len(projects))
}

func ExampleIsNotFound() {
	client, err := keeperhub.NewClient(keeperhub.ClientOptions{Token: os.Getenv("KEEPERHUB_API_KEY")})
	if err != nil {
		log.Fatal(err)
	}

	_, err = client.GetProject(context.Background(), "p1")
	if keeperhub.IsNotFound(err) {
		fmt.Println("the project was deleted")
	}
}
