package main

import (
 "encoding/json"
 "log"
 "net/http"
 "os"
 "strings"
 "sync"
 "time"
 "github.com/google/uuid"
)

type Agent struct { ID string `json:"id"`; Name string `json:"name"`; Description string `json:"description"`; Category string `json:"category"`; Tools []string `json:"tools"`; Status string `json:"status"`; CreatedAt time.Time `json:"createdAt"` }
type Execution struct { ID string `json:"id"`; AgentID string `json:"agentId"`; AgentName string `json:"agentName"`; Status string `json:"status"`; Output string `json:"output"`; StartedAt time.Time `json:"startedAt"`; DurationMs int `json:"durationMs"` }
var mu sync.RWMutex
var agents = []Agent{
 {ID:"agent-health",Name:"Deployment Health Check",Description:"Validate service dependencies and deployment readiness before production releases.",Category:"DevOps",Tools:[]string{"GitLab CI","PostgreSQL","Redis"},Status:"published",CreatedAt:time.Now()},
 {ID:"agent-mr",Name:"AI Merge Request Reviewer",Description:"Review code changes and surface focused, actionable feedback.",Category:"Code review",Tools:[]string{"GitLab","LLM"},Status:"published",CreatedAt:time.Now()},
 {ID:"agent-datadog",Name:"Datadog Incident Investigator",Description:"Correlate logs, metrics, and events to summarize production incidents.",Category:"Observability",Tools:[]string{"Datadog","Logs API"},Status:"published",CreatedAt:time.Now()},
 {ID:"agent-pipeline",Name:"Pipeline Failure Assistant",Description:"Summarize failed CI jobs and recommend actionable fixes.",Category:"DevOps",Tools:[]string{"GitLab Pipelines"},Status:"published",CreatedAt:time.Now()},
}
var executions []Execution
func write(w http.ResponseWriter,status int,v any){w.Header().Set("Content-Type","application/json");w.WriteHeader(status);_ = json.NewEncoder(w).Encode(v)}
func cors(next http.Handler) http.Handler{return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.Header().Set("Access-Control-Allow-Origin","*");w.Header().Set("Access-Control-Allow-Headers","Content-Type, Authorization");w.Header().Set("Access-Control-Allow-Methods","GET, POST, PUT, OPTIONS");if r.Method=="OPTIONS"{w.WriteHeader(http.StatusNoContent);return};next.ServeHTTP(w,r)})}
func main(){
 mux:=http.NewServeMux()
 mux.HandleFunc("/healthz",func(w http.ResponseWriter,r *http.Request){write(w,200,map[string]string{"status":"ok","service":"agenthub-api"})})
 mux.HandleFunc("/api/v1/agents",func(w http.ResponseWriter,r *http.Request){
  switch r.Method {
  case "GET": mu.RLock(); defer mu.RUnlock(); write(w,200,map[string]any{"agents":agents,"total":len(agents)})
  case "POST": var in struct{Name string `json:"name"`;Description string `json:"description"`;Category string `json:"category"`;Tools []string `json:"tools"`}; if json.NewDecoder(r.Body).Decode(&in)!=nil||strings.TrimSpace(in.Name)==""{write(w,400,map[string]string{"error":"name is required"});return}; if in.Category==""{in.Category="Productivity"}; a:=Agent{ID:uuid.NewString(),Name:in.Name,Description:in.Description,Category:in.Category,Tools:in.Tools,Status:"draft",CreatedAt:time.Now()};mu.Lock();agents=append(agents,a);mu.Unlock();write(w,201,a)
  default: write(w,405,map[string]string{"error":"method not allowed"})
  }
 })
 mux.HandleFunc("/api/v1/agents/",func(w http.ResponseWriter,r *http.Request){
  parts:=strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path,"/api/v1/agents/"),"/"),"/"); id:=parts[0]
  if len(parts)==2&&parts[1]=="execute"&&r.Method=="POST"{mu.Lock();var found *Agent;for i:=range agents{if agents[i].ID==id{found=&agents[i];break}};if found==nil{mu.Unlock();write(w,404,map[string]string{"error":"agent not found"});return};e:=Execution{ID:uuid.NewString(),AgentID:id,AgentName:found.Name,Status:"completed",Output:"Prototype execution completed. This run uses simulated results; no external systems were contacted.",StartedAt:time.Now(),DurationMs:420};executions=append([]Execution{e},executions...);mu.Unlock();write(w,201,e);return}
  if len(parts)==1&&r.Method=="GET"{mu.RLock();defer mu.RUnlock();for _,a:=range agents{if a.ID==id{write(w,200,a);return}};write(w,404,map[string]string{"error":"agent not found"});return}
  if len(parts)==2&&parts[1]=="publish"&&r.Method=="POST"{mu.Lock();defer mu.Unlock();for i:=range agents{if agents[i].ID==id{agents[i].Status="published";write(w,200,agents[i]);return}};write(w,404,map[string]string{"error":"agent not found"});return}
  write(w,404,map[string]string{"error":"route not found"})
 })
 mux.HandleFunc("/api/v1/executions",func(w http.ResponseWriter,r *http.Request){if r.Method!="GET"{write(w,405,map[string]string{"error":"method not allowed"});return};mu.RLock();defer mu.RUnlock();write(w,200,map[string]any{"executions":executions,"total":len(executions)})})
 port:=os.Getenv("PORT");if port==""{port="8080"};log.Printf("AgentHub API listening on :%s",port);log.Fatal(http.ListenAndServe(":"+port,cors(mux)))
}
