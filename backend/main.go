package main

import (
 "context"
 "crypto/rand"
 "encoding/hex"
 "encoding/json"
 "fmt"
 "io"
 "log"
 "net"
 "net/http"
 "net/url"
 "os"
 "strings"
 "sync"
 "time"
)

type Agent struct { ID string `json:"id"`; Name string `json:"name"`; Description string `json:"description"`; Category string `json:"category"`; Tools []string `json:"tools"`; Status string `json:"status"`; CreatedAt time.Time `json:"createdAt"` }
type Execution struct { ID string `json:"id"`; AgentID string `json:"agentId"`; AgentName string `json:"agentName"`; Status string `json:"status"`; Output string `json:"output"`; StartedAt time.Time `json:"startedAt"`; DurationMs int `json:"durationMs"` }
var mu sync.RWMutex
var agents = []Agent{
 {ID:"agent-deployment-readiness",Name:"Deployment Readiness Check",Description:"Check configured application, PostgreSQL and Redis endpoints before a release.",Category:"DevOps",Tools:[]string{"HTTP health endpoint","TCP connectivity"},Status:"published",CreatedAt:time.Now()},
 {ID:"agent-url-health",Name:"Public URL Health Checker",Description:"Make a real HTTP request to a public URL and report status, latency and response details.",Category:"DevOps",Tools:[]string{"HTTP","DNS"},Status:"published",CreatedAt:time.Now()},
 {ID:"agent-json-validator",Name:"JSON Validator & Formatter",Description:"Validate JSON input and return formatted JSON or a precise parsing error.",Category:"Productivity",Tools:[]string{"JSON parser"},Status:"published",CreatedAt:time.Now()},
 {ID:"agent-log-analyzer",Name:"Log Error Analyzer",Description:"Analyze pasted application logs and count errors, warnings and common error lines.",Category:"Observability",Tools:[]string{"Text analysis"},Status:"published",CreatedAt:time.Now()},
 {ID:"agent-health",Name:"Deployment Health Check",Description:"Validate service dependencies and deployment readiness before production releases.",Category:"DevOps",Tools:[]string{"GitLab CI","PostgreSQL","Redis"},Status:"published",CreatedAt:time.Now()},
 {ID:"agent-mr",Name:"AI Merge Request Reviewer",Description:"Review code changes and surface focused, actionable feedback. Requires an LLM integration.",Category:"Code review",Tools:[]string{"GitLab","LLM"},Status:"draft",CreatedAt:time.Now()},
}
var executions []Execution
func newID() string { b:=make([]byte,16); if _,err:=rand.Read(b);err!=nil{return fmt.Sprintf("run-%d",time.Now().UnixNano())}; return hex.EncodeToString(b) }
func write(w http.ResponseWriter,status int,v any){w.Header().Set("Content-Type","application/json");w.WriteHeader(status);_ = json.NewEncoder(w).Encode(v)}
func publicURL(raw string)(*url.URL,error){
 u,err:=url.ParseRequestURI(strings.TrimSpace(raw));if err!=nil{return nil,fmt.Errorf("enter a valid URL including https://")};if u.Scheme!="http"&&u.Scheme!="https"{return nil,fmt.Errorf("only http and https URLs are supported")};if u.User!=nil||u.Hostname()==""{return nil,fmt.Errorf("URL must have a valid public hostname")};host:=strings.ToLower(u.Hostname());if host=="localhost"||strings.HasSuffix(host,".localhost")||host=="metadata.google.internal"{return nil,fmt.Errorf("local and metadata hosts are blocked")};ips,err:=net.DefaultResolver.LookupIP(context.Background(),"ip",host);if err!=nil{return nil,fmt.Errorf("DNS lookup failed: %v",err)};for _,ip:=range ips{if ip.IsPrivate()||ip.IsLoopback()||ip.IsLinkLocalUnicast()||ip.IsLinkLocalMulticast()||ip.IsUnspecified(){return nil,fmt.Errorf("private or local network targets are blocked")}};return u,nil
}
func runAgent(id string,in map[string]string)(string,error){
 switch id {
 case "agent-deployment-readiness":
  targets:=[]struct{name,env string;kind string}{{"Application health URL","APP_HEALTH_URL","http"},{"PostgreSQL","POSTGRES_ADDR","tcp"},{"Redis","REDIS_ADDR","tcp"}}
  var lines []string;passed,configured:=0,0
  for _,t:=range targets{raw:=strings.TrimSpace(os.Getenv(t.env));if raw==""{lines=append(lines,t.name+": NOT CONFIGURED ("+t.env+")");continue};configured++;start:=time.Now();var err error
   if t.kind=="http"{var u *url.URL;u,err=publicURL(raw);if err==nil{client:=&http.Client{Timeout:4*time.Second};var req *http.Request;req,err=http.NewRequest("GET",u.String(),nil);if err==nil{var resp *http.Response;resp,err=client.Do(req);if err==nil{resp.Body.Close();if resp.StatusCode<200||resp.StatusCode>=400{err=fmt.Errorf("HTTP %s",resp.Status)}}}}}else{conn,e:=net.DialTimeout("tcp",raw,3*time.Second);err=e;if conn!=nil{conn.Close()}}
   if err!=nil{lines=append(lines,fmt.Sprintf("%s: FAIL (%v)",t.name,err))}else{passed++;lines=append(lines,fmt.Sprintf("%s: OK (%d ms)",t.name,time.Since(start).Milliseconds()))}
  }
  if configured==0{return "Deployment readiness could not be fully checked. Configure APP_HEALTH_URL, POSTGRES_ADDR and REDIS_ADDR in the backend environment.\n\n"+strings.Join(lines,"\n"),nil}
  return fmt.Sprintf("Deployment readiness results: %d/%d configured checks passed\n\n%s\n\nOnly endpoints configured in the backend environment are checked.",passed,configured,strings.Join(lines,"\n")),nil
 case "agent-url-health":
  u,err:=publicURL(in["url"]);if err!=nil{return "",err};client:=&http.Client{Timeout:8*time.Second,CheckRedirect:func(req *http.Request,via []*http.Request)error{if len(via)>=3{return fmt.Errorf("too many redirects")};_,e:=publicURL(req.URL.String());return e}}
  start:=time.Now();req,err:=http.NewRequest("GET",u.String(),nil);if err!=nil{return "",err};req.Header.Set("User-Agent","AgentHub-HealthChecker/1.0");resp,err:=client.Do(req);if err!=nil{return "",fmt.Errorf("request failed: %v",err)};defer resp.Body.Close();_,_=io.Copy(io.Discard,io.LimitReader(resp.Body,4096));latency:=time.Since(start).Milliseconds();return fmt.Sprintf("URL: %s\nHTTP status: %s\nLatency: %d ms\nResult: %s",u.Redacted(),resp.Status,latency,map[bool]string{true:"HEALTHY",false:"UNHEALTHY"}[resp.StatusCode>=200&&resp.StatusCode<400]),nil
 case "agent-json-validator":
  raw:=in["text"];if strings.TrimSpace(raw)==""{return "",fmt.Errorf("paste JSON in the input field")};var v any;if err:=json.Unmarshal([]byte(raw),&v);err!=nil{return "",fmt.Errorf("invalid JSON: %v",err)};pretty,err:=json.MarshalIndent(v,"","  ");if err!=nil{return "",err};return "Valid JSON ✓\n\nFormatted output:\n"+string(pretty),nil
 case "agent-log-analyzer":
  raw:=in["text"];if strings.TrimSpace(raw)==""{return "",fmt.Errorf("paste log lines in the input field")};lines:=strings.Split(raw,"\n");var errors,warnings int;examples:=[]string{};for _,line:=range lines{lower:=strings.ToLower(line);if strings.Contains(lower,"error")||strings.Contains(lower,"fatal")||strings.Contains(lower,"panic"){errors++;if len(examples)<5{examples=append(examples,strings.TrimSpace(line))}}else if strings.Contains(lower,"warn"){warnings++}};return fmt.Sprintf("Log analysis complete\nTotal lines: %d\nErrors/Fatals/Panics: %d\nWarnings: %d\n\nSample error lines:\n%s",len(lines),errors,warnings,strings.Join(examples,"\n")),nil
 default:return "",fmt.Errorf("this agent is a catalogue placeholder and has no runtime configured yet")
 }
}
func cors(next http.Handler) http.Handler{return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.Header().Set("Access-Control-Allow-Origin","*");w.Header().Set("Access-Control-Allow-Headers","Content-Type, Authorization");w.Header().Set("Access-Control-Allow-Methods","GET, POST, PUT, OPTIONS");if r.Method=="OPTIONS"{w.WriteHeader(http.StatusNoContent);return};next.ServeHTTP(w,r)})}
func main(){
 mux:=http.NewServeMux()
 mux.HandleFunc("/healthz",func(w http.ResponseWriter,r *http.Request){write(w,200,map[string]string{"status":"ok","service":"agenthub-api"})})
 mux.HandleFunc("/api/v1/agents",func(w http.ResponseWriter,r *http.Request){switch r.Method{case "GET":mu.RLock();defer mu.RUnlock();write(w,200,map[string]any{"agents":agents,"total":len(agents)});case "POST":var in struct{Name string `json:"name"`;Description string `json:"description"`;Category string `json:"category"`;Tools []string `json:"tools"`};if json.NewDecoder(r.Body).Decode(&in)!=nil||strings.TrimSpace(in.Name)==""{write(w,400,map[string]string{"error":"name is required"});return};if in.Category==""{in.Category="Productivity"};a:=Agent{ID:newID(),Name:in.Name,Description:in.Description,Category:in.Category,Tools:in.Tools,Status:"draft",CreatedAt:time.Now()};mu.Lock();agents=append(agents,a);mu.Unlock();write(w,201,a);default:write(w,405,map[string]string{"error":"method not allowed"})}})
 mux.HandleFunc("/api/v1/agents/",func(w http.ResponseWriter,r *http.Request){parts:=strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path,"/api/v1/agents/"),"/"),"/");id:=parts[0]
  if len(parts)==2&&parts[1]=="execute"&&r.Method=="POST"{var in map[string]string;if err:=json.NewDecoder(r.Body).Decode(&in);err!=nil&&err!=io.EOF{write(w,400,map[string]string{"error":"invalid request body"});return};mu.RLock();var found *Agent;for i:=range agents{if agents[i].ID==id{copy:=agents[i];found=&copy;break}};mu.RUnlock();if found==nil{write(w,404,map[string]string{"error":"agent not found"});return};start:=time.Now();output,err:=runAgent(id,in);status:="completed";if err!=nil{status="failed";output=err.Error()};e:=Execution{ID:newID(),AgentID:id,AgentName:found.Name,Status:status,Output:output,StartedAt:start,DurationMs:int(time.Since(start).Milliseconds())};mu.Lock();executions=append([]Execution{e},executions...);mu.Unlock();code:=201;if err!=nil{code=422};write(w,code,e);return}
  if len(parts)==1&&r.Method=="GET"{mu.RLock();defer mu.RUnlock();for _,a:=range agents{if a.ID==id{write(w,200,a);return}};write(w,404,map[string]string{"error":"agent not found"});return}
  if len(parts)==2&&parts[1]=="publish"&&r.Method=="POST"{mu.Lock();defer mu.Unlock();for i:=range agents{if agents[i].ID==id{agents[i].Status="published";write(w,200,agents[i]);return}};write(w,404,map[string]string{"error":"agent not found"});return};write(w,404,map[string]string{"error":"route not found"})})
 mux.HandleFunc("/api/v1/executions",func(w http.ResponseWriter,r *http.Request){if r.Method!="GET"{write(w,405,map[string]string{"error":"method not allowed"});return};mu.RLock();defer mu.RUnlock();write(w,200,map[string]any{"executions":executions,"total":len(executions)})})
 port:=os.Getenv("PORT");if port==""{port="8080"};log.Printf("AgentHub API listening on :%s",port);log.Fatal(http.ListenAndServe(":"+port,cors(mux)))
}
