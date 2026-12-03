package keeperhub_test

import (
	"context"
	"encoding/json"
	"errors"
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

func ExampleClient_PutWorkflowByKey() {
	client, err := keeperhub.NewClient(keeperhub.ClientOptions{Token: os.Getenv("KEEPERHUB_API_KEY")})
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	current, err := client.GetWorkflowByKey(ctx, "acme/balance-alerts")
	if err != nil {
		log.Fatal(err)
	}

	result, err := client.PutWorkflowByKey(ctx, "acme/balance-alerts", keeperhub.WorkflowInput{
		Name:    "Balance alerts",
		Enabled: true,
		Nodes:   current.Nodes,
		Edges:   current.Edges,
	}, keeperhub.WithIfMatch(current.Meta.ETag))

	var apiErr *keeperhub.APIError
	switch {
	case keeperhub.IsPreconditionFailed(err) && errors.As(err, &apiErr):
		fmt.Println("changed elsewhere; the server now holds", apiErr.CurrentETag())
	case keeperhub.IsNonCanonicalDefinition(err) && errors.As(err, &apiErr):
		for _, issue := range apiErr.DefinitionIssues() {
			fmt.Println(issue.Path, issue.Message)
		}
	case err != nil:
		log.Fatal(err)
	default:
		for _, warning := range result.Warnings {
			fmt.Println("warning:", warning.Message)
		}
		fmt.Println("changed:", result.Changed, "etag:", result.Meta.ETag)
	}
}

func ExampleClient_GetWorkflowByKey() {
	client, err := keeperhub.NewClient(keeperhub.ClientOptions{Token: os.Getenv("KEEPERHUB_API_KEY")})
	if err != nil {
		log.Fatal(err)
	}

	workflow, err := client.GetWorkflowByKey(context.Background(), "acme/balance-alerts")
	if keeperhub.IsNotFound(err) {
		fmt.Println("no live workflow holds the key")
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(workflow.Meta.ID, workflow.Name)
}

func ExampleClient_UpdateWorkflow() {
	client, err := keeperhub.NewClient(keeperhub.ClientOptions{Token: os.Getenv("KEEPERHUB_API_KEY")})
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	// Give an existing workflow a key, then take it away again.
	workflow, err := client.UpdateWorkflow(ctx, "w1", keeperhub.WorkflowPatch{Key: keeperhub.Set("acme/balance-alerts")})
	if keeperhub.IsKeyConflict(err) {
		fmt.Println("another workflow already holds the key")
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	_, err = client.UpdateWorkflow(ctx, workflow.Meta.ID, keeperhub.WorkflowPatch{Key: keeperhub.Null[string]()},
		keeperhub.WithIfMatch(workflow.Meta.ETag))
	if err != nil {
		log.Fatal(err)
	}
}

func ExampleClient_ListWorkflows() {
	client, err := keeperhub.NewClient(keeperhub.ClientOptions{Token: os.Getenv("KEEPERHUB_API_KEY")})
	if err != nil {
		log.Fatal(err)
	}

	workflows, err := client.ListWorkflows(context.Background(), keeperhub.WorkflowFilter{KeyPrefix: "acme/"})
	if err != nil {
		log.Fatal(err)
	}
	for _, workflow := range workflows {
		fmt.Println(*workflow.Key, workflow.Name)
	}
}

func ExampleClient_DeleteWorkflowByKey() {
	client, err := keeperhub.NewClient(keeperhub.ClientOptions{Token: os.Getenv("KEEPERHUB_API_KEY")})
	if err != nil {
		log.Fatal(err)
	}

	err = client.DeleteWorkflowByKey(context.Background(), "acme/balance-alerts", false)
	if err != nil && !keeperhub.IsNotFound(err) {
		log.Fatal(err)
	}
}

func ExampleClient_CanonicalizeWorkflow() {
	client, err := keeperhub.NewClient(keeperhub.ClientOptions{Token: os.Getenv("KEEPERHUB_API_KEY")})
	if err != nil {
		log.Fatal(err)
	}

	result, err := client.CanonicalizeWorkflow(context.Background(), keeperhub.CanonicalizeInput{
		Nodes: json.RawMessage(`[{"id":"t1","type":"trigger","data":{"type":"trigger","label":"Manual","config":{"triggerType":"Manual"}}}]`),
		Edges: json.RawMessage(`[]`),
	})
	if err != nil {
		log.Fatal(err)
	}
	if !result.Valid {
		for _, issue := range result.Issues {
			fmt.Println(issue.Path, issue.Message)
		}
	}
}

func ExampleEqualDefinitions() {
	saved := keeperhub.WorkflowDefinition{
		Nodes: json.RawMessage(`[{"id":"a1","type":"action","data":{"label":"Check","config":{"limit":100}}}]`),
		Edges: json.RawMessage(`[]`),
	}
	edited := keeperhub.WorkflowDefinition{
		Nodes: json.RawMessage(`[{"type":"action","id":"a1","position":{"x":40,"y":80},
			"data":{"status":"success","config":{"limit":1e2},"label":"Check"}}]`),
		Edges: json.RawMessage(`[]`),
	}

	equal, err := keeperhub.EqualDefinitions(saved, edited)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(equal)
	// Output: true
}

func ExampleDefinitionDifferences() {
	local := keeperhub.WorkflowDefinition{
		Nodes: json.RawMessage(`[{"id":"a1","type":"action","data":{"label":"Check","config":{"limit":100,"note":"x"}}}]`),
		Edges: json.RawMessage(`[{"id":"e1","source":"t1","target":"a1"}]`),
	}
	canonical := keeperhub.WorkflowDefinition{
		Nodes: json.RawMessage(`[{"id":"a1","type":"action","data":{"label":"Check","config":{"limit":200,"id":"c1"}}}]`),
		Edges: json.RawMessage(`[{"id":"e1","source":"t1","target":"a2"}]`),
	}

	differences, err := keeperhub.DefinitionDifferences(local, canonical)
	if err != nil {
		log.Fatal(err)
	}
	for _, difference := range differences {
		fmt.Printf("%s (%s)\n", difference.Path, difference.Kind)
	}
	// Output:
	// nodes[0].data.config.id (added)
	// nodes[0].data.config.limit (changed)
	// nodes[0].data.config.note (removed)
	// edges[0].target (changed)
}
