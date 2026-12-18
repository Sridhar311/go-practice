package main
import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)
func divide(a,b float64) (float64,error){
		if b==0{
			return 0,fmt.Errorf("Cannot divide by zero")
		}
		return a/b,nil

	}
func nothing(){
	fmt.Println("Nothing returns")
	for i:=0;i<5;i++{ //for loop
		fmt.Print(" ",i)
	}
	fmt.Println()
	i:=20
	for(i>10){ // while as we dont have sepearte while loop we uses for like this
		fmt.Print(" ",i)
		i--
	}
	fruits:=[]string{"apple","Mango","Banana"}
	fmt.Println("\n",fruits[0:1])//slicing
}

func (a Agent) SetNameWrong(n string){
	a.Name=n
}

func (a *Agent) SetName(n string){
	a.Name=n
}
type Agent struct{
	Name string
	Description string
	MaxRetries int
}
func (a Agent) Describe() string{
	return a.Name + ":" + a.Description
}
type Speaker interface{
	Speak() string
}
type Dog struct{}
type Robot struct {Model string}
func (d Dog) Speak() string {
	return "Bow bow"
}
func (r Robot) Speak() string{
	return "Beep from "+r.Model
}
func introduce(s Speaker){
	fmt.Println(s.Speak())
}

type GetWeatherArgs struct{
	City string `json:"city" jsonschema:"The city to get weather for"`
}
func sayHi(name string) {
    fmt.Println("hi", name)
}

// slices - append grows it, range gives index and value
func slices(){
	nums:=[]int{3,1,4}
	nums=append(nums,1,5)
	fmt.Println(nums,len(nums),cap(nums))
	for i,n:=range nums{
		fmt.Print(i,"=",n," ")
	}
	fmt.Println()
	for _,n:=range nums{ // _ if we dont need index
		fmt.Print(n*2," ")
	}
	fmt.Println()
}

// maps = dict in python
func maps(){
	ages:=map[string]int{"asha":21,"ravi":25}
	ages["kiran"]=30
	delete(ages,"ravi")
	age,ok:=ages["ravi"] // ok is false if key not there, age is 0
	fmt.Println(age,ok)
	for name,age:=range ages{ // order is random every run!
		fmt.Println(name,age)
	}
}

func grade(marks int) string{
	switch { // no break needed in go
	case marks>=90:
		return "A"
	case marks>=75:
		return "B"
	case marks>=50:
		return "C"
	default:
		return "fail"
	}
}

// ...int means any number of args, comes as a slice
func sum(nums ...int) int{
	total:=0
	for _,n:=range nums{
		total+=n
	}
	return total
}

// closure - inner func remembers count
func counter() func() int{
	count:=0
	return func() int{
		count++
		return count
	}
}

func pointers(){
	x:=10
	p:=&x // p holds address of x
	*p=20 // changing through pointer changes x
	fmt.Println(x,p)
}

// defer runs when function ends, last defer runs first
func deferDemo(){
	defer fmt.Println("defer 1")
	defer fmt.Println("defer 2")
	fmt.Println("normal")
}

// custom error
var ErrNotFound=errors.New("not found")

func findAgent(name string) (Agent,error){
	agents:=map[string]Agent{"jarvis":{Name:"Jarvis"}}
	a,ok:=agents[name]
	if !ok{
		return Agent{},fmt.Errorf("agent %q: %w",name,ErrNotFound) // %w wraps the error
	}
	return a,nil
}

// type switch - check what type is inside interface
func whatIs(v any){
	switch t:=v.(type){
	case int:
		fmt.Println("int",t)
	case string:
		fmt.Println("string",t)
	case Speaker:
		fmt.Println("speaker says",t.Speak())
	default:
		fmt.Printf("dont know %T\n",t)
	}
}

// embedding - ChatAgent gets all fields and methods of Agent
type ChatAgent struct{
	Agent
	Model string
}

// generics - works for int, float64, anything in the constraint
func Max[T int|float64|string](a,b T) T{
	if a>b{
		return a
	}
	return b
}

func jsonDemo(){
	args:=GetWeatherArgs{City:"Chennai"}
	b,err:=json.Marshal(args) // struct -> json, uses the json tag
	if err!=nil{
		log.Fatal(err)
	}
	fmt.Println(string(b))

	var back GetWeatherArgs
	json.Unmarshal([]byte(`{"city":"Tokyo"}`),&back) // json -> struct, needs pointer
	fmt.Println(back.City)
}

func stringsDemo(){
	s:="  Hello Go World  "
	fmt.Println(strings.TrimSpace(s))
	fmt.Println(strings.ToUpper(s))
	fmt.Println(strings.Contains(s,"Go"))
	fmt.Println(strings.Split("a,b,c",","))
	fmt.Println(strings.Fields(s)) // split on spaces
	fmt.Printf("%q\n",s)
}

// panic crashes, recover in defer catches it
func safeDivide(a,b int) (res int){
	defer func(){
		if r:=recover();r!=nil{
			fmt.Println("recovered:",r)
			res=-1
		}
	}()
	return a/b
}

// waitgroup instead of time.Sleep, waits exactly till all done
func waitGroupDemo(){
	var wg sync.WaitGroup
	for _,name:=range []string{"a","b","c"}{
		wg.Add(1)
		go func(){
			defer wg.Done()
			fmt.Println("worker",name)
		}()
	}
	wg.Wait()
}

// channels - goroutines send results back
func square(n int,ch chan int){
	ch<-n*n
}

func channelDemo(){
	ch:=make(chan int)
	for i:=1;i<=3;i++{
		go square(i,ch)
	}
	for i:=0;i<3;i++{
		fmt.Println(<-ch) // order can change
	}

	// select waits for whichever is ready first
	done:=make(chan string)
	go func(){
		time.Sleep(500*time.Millisecond)
		done<-"finished"
	}()
	select{
	case msg:=<-done:
		fmt.Println(msg)
	case <-time.After(time.Second):
		fmt.Println("timeout")
	}
}

func main(){

	a,err:=(divide(4,2))
	if(err!=nil){
		log.Fatal(err)
	}
	fmt.Println(a)
	nothing()
	agent:=Agent{Name:"Jarvis",Description:"Interact with user and answers"}
	fmt.Println(agent.Name)
	fmt.Println(agent.Description)
	fmt.Println(agent.Describe())
	agent.SetNameWrong("Doom")
	fmt.Println(agent.Name)
	agent.SetName("Dame")
	fmt.Println(agent.Name)
	introduce(Dog{})
	introduce(Robot{Model:"R2"})
	go sayHi("Asha")   // runs concurrently
    go sayHi("Ravi")
    time.Sleep(time.Second)

	fmt.Println("--- slices")
	slices()
	fmt.Println("--- maps")
	maps()
	fmt.Println("--- switch")
	fmt.Println(grade(95),grade(60),grade(10))
	fmt.Println("--- variadic")
	fmt.Println(sum(),sum(1,2),sum(1,2,3,4))
	nums:=[]int{5,5,5}
	fmt.Println(sum(nums...)) // ... to pass a slice
	fmt.Println("--- closure")
	next:=counter()
	fmt.Println(next(),next(),next())
	fmt.Println("--- pointers")
	pointers()
	fmt.Println("--- defer")
	deferDemo()
	fmt.Println("--- errors")
	_,err=findAgent("friday")
	fmt.Println(err)
	if errors.Is(err,ErrNotFound){ // works even after wrapping
		fmt.Println("yes its not found error")
	}
	fmt.Println("--- type switch")
	whatIs(42)
	whatIs("hi")
	whatIs(Dog{})
	whatIs(3.14)
	fmt.Println("--- embedding")
	ca:=ChatAgent{Agent:Agent{Name:"Gemini",Description:"chats"},Model:"flash-lite"}
	fmt.Println(ca.Name,ca.Model) // ca.Name directly, no ca.Agent.Name needed
	fmt.Println(ca.Describe())
	fmt.Println("--- generics")
	fmt.Println(Max(3,7),Max(2.5,1.5),Max("apple","mango"))
	fmt.Println("--- json")
	jsonDemo()
	fmt.Println("--- strings")
	stringsDemo()
	fmt.Println("--- panic recover")
	fmt.Println(safeDivide(10,2),safeDivide(1,0))
	fmt.Println("--- waitgroup")
	waitGroupDemo()
	fmt.Println("--- channels")
	channelDemo()
}
