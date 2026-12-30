package main

import (
 "bytes"
 "context"
 "crypto/rand"
 "database/sql"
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
 "time"

 _ "github.com/jackc/pgx/v5/stdlib"
)

type Agent struct { ID string `json:"id"`; Name string `json:"name"`; Description string `json:"description"`; Category string `json:"category"`; Tools []string `json:"tools"`; Status string `json:"status"`; CreatedAt time.Time `json:"createdAt"` }
type Execution struct { ID string `json:"id"`; AgentID string `json:"agentId"`; AgentName string `json:"agentName"`; Status string `json:"status"`; Output string `json:"output"`; StartedAt time.Time `json:"startedAt"`; DurationMs int `json:"durationMs"` }
var db *sql.DB

func newID() string { b:=make([]byte,16); if _,err:=rand.Read(b);err!=nil{return fmt.Sprintf("run-%d",time.Now().UnixNano())}; return hex.EncodeToString(b) }
func write(w http.ResponseWriter,status int,v any){w.Header().Set("Content-Type","application/json");w.WriteHeader(status);_ = json.NewEncoder(w).Encode(v)}
func initDB() error {
 dsn:=strings.TrimSpace(os.Getenv("DATABASE_URL")); if dsn=="" { return fmt.Errorf("DATABASE_URL is not configured") }
 var err error
 db,err=sql.Open("pgx",dsn); if err!=nil{return err}
 db.SetMaxOpenConns(5); db.SetMaxIdleConns(2); db.SetConnMaxLifetime(30*time.Minute)
 ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second); defer cancel()
 if err=db.PingContext(ctx);err!=nil{return err}
 _,err=db.ExecContext(ctx,`CREATE TABLE IF NOT EXISTS agents (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
 category TEXT NOT NULL DEFAULT 'Productivity', tools JSONB NOT NULL DEFAULT '[]'::jsonb,
 status TEXT NOT NULL DEFAULT 'draft', created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
 )`)
 if err!=nil{return err}
 _,err=db.ExecContext(ctx,`CREATE TABLE IF NOT EXISTS executions (
 id TEXT PRIMARY KEY, agent_id TEXT NOT NULL, agent_name TEXT NOT NULL,
 status TEXT NOT NULL, output TEXT NOT NULL DEFAULT '', started_at TIMESTAMPTZ NOT NULL,
 duration_ms INTEGER NOT NULL DEFAULT 0
 )`)
 if err!=nil{return err}
 seeds:=[]Agent{
 {ID:"agent-deployment-readiness",Name:"Deployment Readiness Check",Description:"Check configured application, PostgreSQL and Redis endpoints before a release.",Category:"DevOps",Tools:[]string{"HTTP health endpoint","TCP connectivity"},Status:"published"},
 {ID:"agent-url-health",Name:"Public URL Health Checker",Description:"Make a real HTTP request to a public URL and report status, latency and response details.",Category:"DevOps",Tools:[]string{"HTTP","DNS"},Status:"published"},
 {ID:"agent-json-validator",Name:"JSON Validator & Formatter",Description:"Validate JSON input and return formatted JSON or a precise parsing error.",Category:"Productivity",Tools:[]string{"JSON parser"},Status:"published"},
 {ID:"agent-log-analyzer",Name:"Log Error Analyzer",Description:"Analyze pasted application logs and count errors, warnings and common error lines.",Category:"Observability",Tools:[]string{"Text analysis"},Status:"published"},
 {ID:"agent-ai-assistant",Name:"GPT Agent Assistant",Description:"Use OpenAI GPT to reason through engineering tasks and produce structured plans and recommendations.",Category:"AI",Tools:[]string{"OpenAI Responses API"},Status:"published"},
 {ID:"agent-health",Name:"Deployment Health Check",Description:"Validate service dependencies and deployment readiness before production releases.",Category:"DevOps",Tools:[]string{"GitLab CI","PostgreSQL","Redis"},Status:"published"},
 {ID:"agent-mr",Name:"AI Merge Request Reviewer",Description:"Review code changes and surface focused, actionable feedback. Requires an LLM integration.",Category:"Code review",Tools:[]string{"GitLab","LLM"},Status:"draft"},
 }
 for _,a:=range seeds { tools,_:=json.Marshal(a.Tools); _,err=db.ExecContext(ctx,`INSERT INTO agents(id,name,description,category,tools,status) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(id) DO NOTHING`,a.ID,a.Name,a.Description,a.Category,tools,a.Status); if err!=nil{return err} }
 return nil
}
func publicURL(raw string)(*url.URL,error){
 u,err:=url.ParseRequestURI(strings.TrimSpace(raw));if err!=nil{return nil,fmt.Errorf("enter a valid URL including https://")};if u.Scheme!="http"&&u.Scheme!="https"{return nil,fmt.Errorf("only http and https URLs are supported")};if u.User!=nil||u.Hostname()==""{return nil,fmt.Errorf("URL must have a valid public hostname")};host:=strings.ToLower(u.Hostname());if host=="localhost"||strings.HasSuffix(host,".localhost")||host=="metadata.google.internal"{return nil,fmt.Errorf("local and metadata hosts are blocked")};ips,err:=net.DefaultResolver.LookupIP(context.Background(),"ip",host);if err!=nil{return nil,fmt.Errorf("DNS lookup failed: %v",err)};for _,ip:=range ips{if ip.IsPrivate()||ip.IsLoopback()||ip.IsLinkLocalUnicast()||ip.IsLinkLocalMulticast()||ip.IsUnspecified(){return nil,fmt.Errorf("private or local network targets are blocked")}};return u,nil
}
type openAIResponse struct {
 Output []json.RawMessage `json:"output"`
 Error *struct { Message string `json:"message"` } `json:"error"`
}
func checkPublicURL(raw string) (string,error) {
 u,err:=publicURL(raw); if err!=nil{return "",err}
 client:=&http.Client{Timeout:8*time.Second,CheckRedirect:func(req *http.Request,via []*http.Request)error{if len(via)>=3{return fmt.Errorf("too many redirects")};_,e:=publicURL(req.URL.String());return e}}
 start:=time.Now();req,err:=http.NewRequest("GET",u.String(),nil);if err!=nil{return "",err};req.Header.Set("User-Agent","AgentHub-AgentRuntime/1.0")
 resp,err:=client.Do(req);if err!=nil{return "",err};defer resp.Body.Close();_,_=io.Copy(io.Discard,io.LimitReader(resp.Body,4096))
 state:="HEALTHY";if resp.StatusCode<200||resp.StatusCode>=400{state="UNHEALTHY"}
 return fmt.Sprintf("URL: %s\\nHTTP status: %s\\nLatency: %d ms\\nResult: %s",u.Redacted(),resp.Status,time.Since(start).Milliseconds(),state),nil
}
func executeAgentTool(name string,args string) (string,error) {
 switch name {
 case "check_public_url":
  var in struct{ URL string `json:"url"` };if err:=json.Unmarshal([]byte(args),&in);err!=nil{return "",fmt.Errorf("invalid tool arguments")}
  if strings.TrimSpace(in.URL)==""{return "",fmt.Errorf("url is required")}
  return checkPublicURL(in.URL)
 default:return "",fmt.Errorf("tool is not allowlisted: %s",name)
 }
}
func runOpenAI(ctx context.Context, task string) (string,error) {
 key:=strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
 if key=="" { return "",fmt.Errorf("OpenAI is not configured. Add OPENAI_API_KEY to the agenthub-api Render environment.") }
 model:=strings.TrimSpace(os.Getenv("OPENAI_MODEL")); if model=="" { model="gpt-6.2-sol" }
 tools:=[]any{map[string]any{"type":"function","name":"check_public_url","description":"Make a real HTTP health check against a user-supplied public URL. Private, loopback, link-local and metadata network targets are blocked.","parameters":map[string]any{"type":"object","properties":map[string]any{"url":map[string]any{"type":"string","description":"Public HTTP or HTTPS URL to check"}},"required":[]string{"url"},"additionalProperties":false},"strict":true}}
 input:=[]any{map[string]any{"role":"user","content":task}}
 client:=&http.Client{Timeout:60*time.Second}
 for turn:=0;turn<5;turn++ {
  body:=map[string]any{"model":model,"store":false,"instructions":"You are AgentHub, an engineering agent. Use the check_public_url tool when the user asks you to verify a public URL or endpoint. Only claim checks that the tool actually performed. Never claim to have inspected private systems or executed unavailable integrations. Explain tool results and distinguish verified facts from recommendations.","input":input,"tools":tools,"tool_choice":"auto"}
  raw,_:=json.Marshal(body);req,err:=http.NewRequestWithContext(ctx,"POST","https://api.openai.com/v1/responses",bytes.NewReader(raw));if err!=nil{return "",err}
  req.Header.Set("Authorization","Bearer "+key);req.Header.Set("Content-Type","application/json")
  resp,err:=client.Do(req);if err!=nil{return "",fmt.Errorf("OpenAI request failed: %v",err)}
  data,readErr:=io.ReadAll(io.LimitReader(resp.Body,2<<20));resp.Body.Close();if readErr!=nil{return "",readErr}
  var parsed openAIResponse;if err=json.Unmarshal(data,&parsed);err!=nil{return "",fmt.Errorf("could not parse OpenAI response (HTTP %d)",resp.StatusCode)}
  if resp.StatusCode<200||resp.StatusCode>=300 {if parsed.Error!=nil{return "",fmt.Errorf("OpenAI API error: %s",parsed.Error.Message)};return "",fmt.Errorf("OpenAI API returned HTTP %d",resp.StatusCode)}
  var calls []struct{Name string `json:"name"`;Arguments string `json:"arguments"`;CallID string `json:"call_id"`}
  var textOut []string
  for _,rawItem:=range parsed.Output {
   var item map[string]any;if json.Unmarshal(rawItem,&item)!=nil{continue}
   if item["type"]=="function_call" {var c struct{Name string `json:"name"`;Arguments string `json:"arguments"`;CallID string `json:"call_id"`};_ = json.Unmarshal(rawItem,&c);calls=append(calls,c)}
   if item["type"]=="message" {var m struct{Content []struct{Type string `json:"type"`;Text string `json:"text"`} `json:"content"`};_ = json.Unmarshal(rawItem,&m);for _,c:=range m.Content{if c.Type=="output_text"&&c.Text!=""{textOut=append(textOut,c.Text)}}}
   input=append(input,json.RawMessage(rawItem))
  }
  if len(calls)==0 {if len(textOut)==0{return "",fmt.Errorf("OpenAI returned no text output")};return strings.Join(textOut,"\\n"),nil}
  for _,call:=range calls {result,toolErr:=executeAgentTool(call.Name,call.Arguments);if toolErr!=nil{result="Tool error: "+toolErr.Error()};input=append(input,map[string]any{"type":"function_call_output","call_id":call.CallID,"output":result})}
 }
 return "",fmt.Errorf("agent reached the maximum of 5 reasoning/tool turns")
}
func runAgent(id string,in map[string]string)(string,error){
 switch id {
 case "agent-ai-assistant":
  task:=strings.TrimSpace(in["task"]); if task=="" {task=strings.TrimSpace(in["text"])}; if task=="" {return "",fmt.Errorf("enter a task for the GPT agent")}; ctx,cancel:=context.WithTimeout(context.Background(),65*time.Second); defer cancel(); return runOpenAI(ctx,task)
 case "agent-deployment-readiness":
  targets:=[]struct{name,env,kind string}{{"Application health URL","APP_HEALTH_URL","http"},{"PostgreSQL","POSTGRES_ADDR","tcp"},{"Redis","REDIS_ADDR","tcp"}}
  var lines []string;passed,configured:=0,0
  for _,t:=range targets{raw:=strings.TrimSpace(os.Getenv(t.env));if raw==""{lines=append(lines,t.name+": NOT CONFIGURED ("+t.env+")");continue};configured++;start:=time.Now();var err error
   if t.kind=="http"{var u *url.URL;u,err=publicURL(raw);if err==nil{client:=&http.Client{Timeout:4*time.Second};var req *http.Request;req,err=http.NewRequest("GET",u.String(),nil);if err==nil{var resp *http.Response;resp,err=client.Do(req);if err==nil{resp.Body.Close();if resp.StatusCode<200||resp.StatusCode>=400{err=fmt.Errorf("HTTP %s",resp.Status)}}}}}else{conn,e:=net.DialTimeout("tcp",raw,3*time.Second);err=e;if conn!=nil{conn.Close()}}
   if err!=nil{lines=append(lines,fmt.Sprintf("%s: FAIL (%v)",t.name,err))}else{passed++;lines=append(lines,fmt.Sprintf("%s: OK (%d ms)",t.name,time.Since(start).Milliseconds()))}
  }
  if configured==0{return "Deployment readiness could not be fully checked. Configure APP_HEALTH_URL, POSTGRES_ADDR and REDIS_ADDR in the backend environment.\n\n"+strings.Join(lines,"\n"),nil}
  return fmt.Sprintf("Deployment readiness results: %d/%d configured checks passed\n\n%s\n\nOnly endpoints configured in the backend environment are checked.",passed,configured,strings.Join(lines,"\n")),nil
 case "agent-url-health":
  u,err:=publicURL(in["url"]);if err!=nil{return "",err};client:=&http.Client{Timeout:8*time.Second,CheckRedirect:func(req *http.Request,via []*http.Request)error{if len(via)>=3{return fmt.Errorf("too many redirects")};_,e:=publicURL(req.URL.String());return e}}
  start:=time.Now();req,err:=http.NewRequest("GET",u.String(),nil);if err!=nil{return "",err};req.Header.Set("User-Agent","AgentHub-HealthChecker/1.0");resp,err:=client.Do(req);if err!=nil{return "",fmt.Errorf("request failed: %v",err)};defer resp.Body.Close();_,_=io.Copy(io.Discard,io.LimitReader(resp.Body,4096));latency:=time.Since(start).Milliseconds();healthy:=resp.StatusCode>=200&&resp.StatusCode<400;result:="UNHEALTHY";if healthy{result="HEALTHY"};return fmt.Sprintf("URL: %s\nHTTP status: %s\nLatency: %d ms\nResult: %s",u.Redacted(),resp.Status,latency,result),nil
 case "agent-json-validator":
  raw:=in["text"];if strings.TrimSpace(raw)==""{return "",fmt.Errorf("paste JSON in the input field")};var v any;if err:=json.Unmarshal([]byte(raw),&v);err!=nil{return "",fmt.Errorf("invalid JSON: %v",err)};pretty,err:=json.MarshalIndent(v,"","  ");if err!=nil{return "",err};return "Valid JSON ✓\n\nFormatted output:\n"+string(pretty),nil
 case "agent-log-analyzer":
  raw:=in["text"];if strings.TrimSpace(raw)==""{return "",fmt.Errorf("paste log lines in the input field")};lines:=strings.Split(raw,"\n");var errors,warnings int;examples:=[]string{};for _,line:=range lines{lower:=strings.ToLower(line);if strings.Contains(lower,"error")||strings.Contains(lower,"fatal")||strings.Contains(lower,"panic"){errors++;if len(examples)<5{examples=append(examples,strings.TrimSpace(line))}}else if strings.Contains(lower,"warn"){warnings++}};return fmt.Sprintf("Log analysis complete\nTotal lines: %d\nErrors/Fatals/Panics: %d\nWarnings: %d\n\nSample error lines:\n%s",len(lines),errors,warnings,strings.Join(examples,"\n")),nil
 default:return "",fmt.Errorf("this agent is a catalogue placeholder and has no runtime configured yet")
 }
}
func getAgent(id string)(Agent,error){var a Agent;var raw []byte;err:=db.QueryRow(`SELECT id,name,description,category,tools,status,created_at FROM agents WHERE id=$1`,id).Scan(&a.ID,&a.Name,&a.Description,&a.Category,&raw,&a.Status,&a.CreatedAt);if err==nil{err=json.Unmarshal(raw,&a.Tools)};return a,err}
func main(){
 if err:=initDB();err!=nil{log.Fatalf("database initialization failed: %v",err)}
 mux:=http.NewServeMux()
 mux.HandleFunc("/api/v1/runtime/status",func(w http.ResponseWriter,r *http.Request){configured:=strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))!="";model:=strings.TrimSpace(os.Getenv("OPENAI_MODEL"));if model==""{model="gpt-6.3-astra"};write(w,200,map[string]any{"runtime":"openai-responses","provider":"openai","configured":configured,"model":model,"toolsEnabled":true,"availableTools":[]string{"check_public_url"}})})
 mux.HandleFunc("/healthz",func(w http.ResponseWriter,r *http.Request){ctx,cancel:=context.WithTimeout(r.Context(),2*time.Second);defer cancel();if err:=db.PingContext(ctx);err!=nil{write(w,503,map[string]string{"status":"error","database":"unavailable"});return};write(w,200,map[string]string{"status":"ok","service":"agenthub-api","database":"connected"})})
 mux.HandleFunc("/api/v1/agents",func(w http.ResponseWriter,r *http.Request){
  switch r.Method{
  case "GET":
   rows,err:=db.Query(`SELECT id,name,description,category,tools,status,created_at FROM agents ORDER BY created_at,id`);if err!=nil{write(w,500,map[string]string{"error":"database query failed"});return};defer rows.Close();list:=[]Agent{};for rows.Next(){var a Agent;var raw []byte;if err=rows.Scan(&a.ID,&a.Name,&a.Description,&a.Category,&raw,&a.Status,&a.CreatedAt);err!=nil{write(w,500,map[string]string{"error":"database read failed"});return};_ = json.Unmarshal(raw,&a.Tools);list=append(list,a)};write(w,200,map[string]any{"agents":list,"total":len(list)})
  case "POST":
   var in struct{Name string `json:"name"`;Description string `json:"description"`;Category string `json:"category"`;Tools []string `json:"tools"`};if json.NewDecoder(r.Body).Decode(&in)!=nil||strings.TrimSpace(in.Name)==""{write(w,400,map[string]string{"error":"name is required"});return};if in.Category==""{in.Category="Productivity"};if in.Tools==nil{in.Tools=[]string{}};a:=Agent{ID:newID(),Name:in.Name,Description:in.Description,Category:in.Category,Tools:in.Tools,Status:"draft",CreatedAt:time.Now()};raw,_:=json.Marshal(a.Tools);err:=db.QueryRow(`INSERT INTO agents(id,name,description,category,tools,status,created_at) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING created_at`,a.ID,a.Name,a.Description,a.Category,raw,a.Status,a.CreatedAt).Scan(&a.CreatedAt);if err!=nil{write(w,500,map[string]string{"error":"could not save agent"});return};write(w,201,a)
  default:write(w,405,map[string]string{"error":"method not allowed"})
  }
 })
 mux.HandleFunc("/api/v1/agents/",func(w http.ResponseWriter,r *http.Request){
  parts:=strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path,"/api/v1/agents/"),"/"),"/");id:=parts[0]
  if len(parts)==2&&parts[1]=="execute"&&r.Method=="POST"{var in map[string]string;if err:=json.NewDecoder(r.Body).Decode(&in);err!=nil&&err!=io.EOF{write(w,400,map[string]string{"error":"invalid request body"});return};a,err:=getAgent(id);if err==sql.ErrNoRows{write(w,404,map[string]string{"error":"agent not found"});return};if err!=nil{write(w,500,map[string]string{"error":"database read failed"});return};start:=time.Now();output,runErr:=runAgent(id,in);status:="completed";if runErr!=nil{status="failed";output=runErr.Error()};e:=Execution{ID:newID(),AgentID:id,AgentName:a.Name,Status:status,Output:output,StartedAt:start,DurationMs:int(time.Since(start).Milliseconds())};_,err=db.Exec(`INSERT INTO executions(id,agent_id,agent_name,status,output,started_at,duration_ms) VALUES($1,$2,$3,$4,$5,$6,$7)`,e.ID,e.AgentID,e.AgentName,e.Status,e.Output,e.StartedAt,e.DurationMs);if err!=nil{write(w,500,map[string]string{"error":"could not persist execution"});return};code:=201;if runErr!=nil{code=422};write(w,code,e);return}
  if len(parts)==1&&r.Method=="GET"{a,err:=getAgent(id);if err==sql.ErrNoRows{write(w,404,map[string]string{"error":"agent not found"});return};if err!=nil{write(w,500,map[string]string{"error":"database read failed"});return};write(w,200,a);return}
  if len(parts)==2&&parts[1]=="publish"&&r.Method=="POST"{res,err:=db.Exec(`UPDATE agents SET status='published' WHERE id=$1`,id);if err!=nil{write(w,500,map[string]string{"error":"could not publish agent"});return};n,_:=res.RowsAffected();if n==0{write(w,404,map[string]string{"error":"agent not found"});return};a,_:=getAgent(id);write(w,200,a);return}
  write(w,404,map[string]string{"error":"route not found"})
 })
 mux.HandleFunc("/api/v1/executions",func(w http.ResponseWriter,r *http.Request){if r.Method!="GET"{write(w,405,map[string]string{"error":"method not allowed"});return};rows,err:=db.Query(`SELECT id,agent_id,agent_name,status,output,started_at,duration_ms FROM executions ORDER BY started_at DESC LIMIT 200`);if err!=nil{write(w,500,map[string]string{"error":"database query failed"});return};defer rows.Close();list:=[]Execution{};for rows.Next(){var e Execution;if err=rows.Scan(&e.ID,&e.AgentID,&e.AgentName,&e.Status,&e.Output,&e.StartedAt,&e.DurationMs);err!=nil{write(w,500,map[string]string{"error":"database read failed"});return};list=append(list,e)};write(w,200,map[string]any{"executions":list,"total":len(list)})})
 port:=os.Getenv("PORT");if port==""{port="8080"};log.Printf("AgentHub API listening on :%s",port);log.Fatal(http.ListenAndServe(":"+port,cors(mux)))
}
func cors(next http.Handler) http.Handler{return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.Header().Set("Access-Control-Allow-Origin","*");w.Header().Set("Access-Control-Allow-Headers","Content-Type, Authorization");w.Header().Set("Access-Control-Allow-Methods","GET, POST, PUT, OPTIONS");if r.Method=="OPTIONS"{w.WriteHeader(http.StatusNoContent);return};next.ServeHTTP(w,r)})}
