// Standalone example #1 from the article: goroutines + channels worker pool.
// Run: go run ./examples/workerpool
package main

import (
	"fmt"
	"sync"
	"time"
)

func worker(id int, tasks <-chan string, results chan<- string, wg *sync.WaitGroup) {
	defer wg.Done()
	for task := range tasks {
		fmt.Printf("Worker %d processing task: %s\n", id, task)
		time.Sleep(time.Duration(id) * 100 * time.Millisecond)
		results <- fmt.Sprintf("Task %s completed by Worker %d", task, id)
	}
}

func main() {
	const numWorkers = 3
	tasks := make(chan string, 10)
	results := make(chan string, 10)
	var wg sync.WaitGroup

	for i := 1; i <= numWorkers; i++ {
		wg.Add(1)
		go worker(i, tasks, results, &wg)
	}
	for i := 1; i <= 5; i++ {
		tasks <- fmt.Sprintf("Order-%d", i)
	}
	close(tasks)
	wg.Wait()
	close(results)
	for res := range results {
		fmt.Println(res)
	}
	fmt.Println("All tasks processed!")
}
