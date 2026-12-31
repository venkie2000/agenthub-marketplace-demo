package main

import (
 "bytes"
 "bufio"
 "context"
 "crypto/rand"
 "crypto/subtle"
 "database/sql"
 "encoding/hex"
 "encoding/json"
 "fmt"
 "io"
 "log"
 "net/http"
 "os"
 "strings"
 "time"

 _ "github.com/jackc/pgx/v5/stdlib"
)

type Agent struct {
 ID string `json:"id"`
 Name string `json:"name"`
 Description string `json:"description"`
 Category string `json:"category"`
 Tools []string `json:"tools"`
 Status string `json:"status"`
 Provider string `json:"provider"`
 Model string `json:"model"`
 SystemPrompt string `json:"systemPrompt"`
 Temperature float64 `json:"temperature"`
 MaxTokens int `json:"maxTokens"`
 Version int `json:"version"`
 CreatedAt time.Time `json:"createdAt"`
}
type Version struct { AgentID string `json:"agentId"`; Version int `json:"version"`; Config Agent `json:"config"`; CreatedAt time.Time `json:"createdAt"` }
type Execution struct { ID string `json:"id"`; AgentID string `json:"agentId"`; AgentName string `json:"agentName"`; Version int `json:"version"`; Status string `json:"status"`; Output string `json:"output"`; StartedAt time.Time `json:"startedAt"`; DurationMs int `json:"durationMs"` }
var db *sql.DB
func id() string { b:=make([]byte,16); if _,e:=rand.Read(b);e!=nil{return fmt.Sprint(time.Now().UnixNano())};return hex.EncodeToString(b) }
func reply(w http.ResponseWriter,s int,v any){w.Header().Set("Content-Type","application/json");w.WriteHeader(s);_ = json.NewEncoder(w).Encode(v)}
func initDB() error {
 dsn:=strings.TrimSpace(os.Getenv("DATABASE_URL"));if dsn==""{return fmt.Errorf("DATABASE_URL is not configured")}
 var e error;db,e=sql.Open("pgx",dsn);if e!=nil{return e};db.SetMaxOpenConns(8);db.SetMaxIdleConns(3)
 ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second);defer cancel();if e=db.PingContext(ctx);e!=nil{return e}
 stmts:=[]string{
 `CREATE TABLE IF NOT EXISTS agents(id TEXT PRIMARY KEY,name TEXT NOT NULL,description TEXT NOT NULL DEFAULT '',category TEXT NOT NULL DEFAULT 'Productivity',tools JSONB NOT NULL DEFAULT '[]'::jsonb,status TEXT NOT NULL DEFAULT 'draft',created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),provider TEXT NOT NULL DEFAULT 'openai',model TEXT NOT NULL DEFAULT '',system_prompt TEXT NOT NULL DEFAULT '',temperature DOUBLE PRECISION NOT NULL DEFAULT 0.2,max_tokens INTEGER NOT NULL DEFAULT 2000,version INTEGER NOT NULL DEFAULT 1)`,
 `ALTER TABLE agents ADD COLUMN IF NOT EXISTS provider TEXT NOT NULL DEFAULT 'openai'`,
 `ALTER TABLE agents ADD COLUMN IF NOT EXISTS model TEXT NOT NULL DEFAULT ''`,
 `ALTER TABLE agents ADD COLUMN IF NOT EXISTS system_prompt TEXT NOT NULL DEFAULT ''`,
 `ALTER TABLE agents ADD COLUMN IF NOT EXISTS temperature DOUBLE PRECISION NOT NULL DEFAULT 0.2`,
 `ALTER TABLE agents ADD COLUMN IF NOT EXISTS max_tokens INTEGER NOT NULL DEFAULT 2000`,
 `ALTER TABLE agents ADD COLUMN IF NOT EXISTS version INTEGER NOT NULL DEFAULT 1`,
 `CREATE TABLE IF NOT EXISTS agent_versions(agent_id TEXT NOT NULL,version INTEGER NOT NULL,config JSONB NOT NULL,created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),PRIMARY KEY(agent_id,version))`,
 `CREATE TABLE IF NOT EXISTS executions(id TEXT PRIMARY KEY,agent_id TEXT NOT NULL,agent_name TEXT NOT NULL,version INTEGER NOT NULL DEFAULT 1,status TEXT NOT NULL,output TEXT NOT NULL DEFAULT '',started_at TIMESTAMPTZ NOT NULL,duration_ms INTEGER NOT NULL DEFAULT 0)`,
 `ALTER TABLE executions ADD COLUMN IF NOT EXISTS version INTEGER NOT NULL DEFAULT 1`,
 `CREATE TABLE IF NOT EXISTS adlc_initiatives(id TEXT PRIMARY KEY,data JSONB NOT NULL,created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
 `CREATE TABLE IF NOT EXISTS services(id TEXT PRIMARY KEY,name TEXT NOT NULL UNIQUE,repository TEXT NOT NULL DEFAULT '',description TEXT NOT NULL DEFAULT '',owner TEXT NOT NULL DEFAULT '',environment TEXT NOT NULL DEFAULT '',dependencies JSONB NOT NULL DEFAULT '[]'::jsonb,created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
 `CREATE TABLE IF NOT EXISTS workflows(id TEXT PRIMARY KEY,name TEXT NOT NULL,description TEXT NOT NULL DEFAULT '',template_key TEXT NOT NULL DEFAULT '',definition JSONB NOT NULL DEFAULT '{}'::jsonb,status TEXT NOT NULL DEFAULT 'active',created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
 `CREATE TABLE IF NOT EXISTS workflow_runs(id TEXT PRIMARY KEY,workflow_id TEXT NOT NULL REFERENCES workflows(id),status TEXT NOT NULL,task TEXT NOT NULL,thread_id TEXT NOT NULL DEFAULT '',result JSONB NOT NULL DEFAULT '{}'::jsonb,created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
 `CREATE TABLE IF NOT EXISTS webhook_events(event_id TEXT PRIMARY KEY,event_type TEXT NOT NULL,workflow_run_id TEXT NOT NULL,received_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
 `CREATE TABLE IF NOT EXISTS deep_agent_runs(id TEXT PRIMARY KEY,thread_id TEXT NOT NULL DEFAULT '',task TEXT NOT NULL,context JSONB NOT NULL DEFAULT '{}'::jsonb,status TEXT NOT NULL,result JSONB NOT NULL DEFAULT '{}'::jsonb,created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
 `CREATE TABLE IF NOT EXISTS deep_agent_events(id BIGSERIAL PRIMARY KEY,run_id TEXT NOT NULL REFERENCES deep_agent_runs(id) ON DELETE CASCADE,thread_id TEXT NOT NULL DEFAULT '',event_type TEXT NOT NULL,payload JSONB NOT NULL DEFAULT '{}'::jsonb,created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
 }
 for _,q:=range stmts{if _,e=db.ExecContext(ctx,q);e!=nil{return e}}
 _,e=db.ExecContext(ctx,`INSERT INTO workflows(id,name,description,template_key,definition) VALUES('system-pipeline-failure-investigator','Pipeline Failure Investigator','Automatically investigate failed GitLab pipelines.','pipeline_failure','{"version":1,"trigger":"gitlab_pipeline_failed","taskTemplate":"Investigate a failed CI/CD pipeline using the supplied GitLab pipeline metadata. Identify likely root cause, evidence, and recommended fix. Do not claim access to logs unless provided."}'::jsonb) ON CONFLICT(id) DO NOTHING`);if e!=nil{return e}
 seeds:=[]Agent{
 {ID:"agent-deployment-readiness",Name:"Deployment Readiness Check",Description:"Check configured application, PostgreSQL and Redis endpoints before a release.",Category:"DevOps",Tools:[]string{"HTTP health endpoint","TCP connectivity"},Status:"published",Provider:"openai",Temperature:.2,MaxTokens:2000,Version:1},
 {ID:"agent-url-health",Name:"Public URL Health Checker",Description:"Make a real HTTP request to a public URL and report status and latency.",Category:"DevOps",Tools:[]string{"HTTP","DNS"},Status:"published",Provider:"openai",Temperature:.2,MaxTokens:2000,Version:1},
 {ID:"agent-json-validator",Name:"JSON Validator & Formatter",Description:"Validate and format JSON with precise parsing errors.",Category:"Productivity",Tools:[]string{"JSON parser"},Status:"published",Provider:"openai",Temperature:.2,MaxTokens:2000,Version:1},
 {ID:"agent-log-analyzer",Name:"Log Error Analyzer",Description:"Analyze pasted application logs and identify common errors and warnings.",Category:"Observability",Tools:[]string{"Text analysis"},Status:"published",Provider:"openai",Temperature:.2,MaxTokens:2000,Version:1},
 {ID:"agent-ai-assistant",Name:"GPT Agent Assistant",Description:"A configurable engineering assistant powered by the OpenAI Responses API.",Category:"AI",Tools:[]string{"OpenAI Responses API","Public URL check"},Status:"published",Provider:"openai",Temperature:.2,MaxTokens:2000,Version:1},
 }
 for _,a:=range seeds{raw,_:=json.Marshal(a.Tools);_,e=db.ExecContext(ctx,`INSERT INTO agents(id,name,description,category,tools,status,provider,model,system_prompt,temperature,max_tokens,version) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,1) ON CONFLICT(id) DO NOTHING`,a.ID,a.Name,a.Description,a.Category,raw,a.Status,a.Provider,a.Model,a.SystemPrompt,a.Temperature,a.MaxTokens);if e!=nil{return e}}
 rows,e:=db.QueryContext(ctx,`SELECT id,name,description,category,tools,status,provider,model,system_prompt,temperature,max_tokens,version,created_at FROM agents a WHERE NOT EXISTS(SELECT 1 FROM agent_versions v WHERE v.agent_id=a.id AND v.version=a.version)`);if e!=nil{return e}
 var missing []Agent
 for rows.Next(){var a Agent;var raw []byte;if e=rows.Scan(&a.ID,&a.Name,&a.Description,&a.Category,&raw,&a.Status,&a.Provider,&a.Model,&a.SystemPrompt,&a.Temperature,&a.MaxTokens,&a.Version,&a.CreatedAt);e!=nil{rows.Close();return e};_ = json.Unmarshal(raw,&a.Tools);missing=append(missing,a)}
 rows.Close()
 for _,a:=range missing{raw,_:=json.Marshal(a);if _,e=db.ExecContext(ctx,`INSERT INTO agent_versions(agent_id,version,config) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`,a.ID,a.Version,raw);e!=nil{return e}}
 return nil
}
func scanAgent(row interface{Scan(...any)error})(Agent,error){var a Agent;var raw []byte;e:=row.Scan(&a.ID,&a.Name,&a.Description,&a.Category,&raw,&a.Status,&a.Provider,&a.Model,&a.SystemPrompt,&a.Temperature,&a.MaxTokens,&a.Version,&a.CreatedAt);if e==nil{e=json.Unmarshal(raw,&a.Tools)};return a,e}
const agentCols=`id,name,description,category,tools,status,provider,model,system_prompt,temperature,max_tokens,version,created_at`
func getAgent(id string)(Agent,error){return scanAgent(db.QueryRow(`SELECT `+agentCols+` FROM agents WHERE id=$1`,id))}
func getVersion(agentID string,n int)(Agent,error){var a Agent;var raw []byte;e:=db.QueryRow(`SELECT config FROM agent_versions WHERE agent_id=$1 AND version=$2`,agentID,n).Scan(&raw);if e==nil{e=json.Unmarshal(raw,&a)};return a,e}
func saveVersion(a Agent)error{raw,e:=json.Marshal(a);if e!=nil{return e};_,e=db.Exec(`INSERT INTO agent_versions(agent_id,version,config) VALUES($1,$2,$3)`,a.ID,a.Version,raw);return e}
func runAI(ctx context.Context,a Agent,task string)(string,error){
 key:=strings.TrimSpace(os.Getenv("OPENAI_API_KEY"));if key==""{return "",fmt.Errorf("OpenAI is not configured. Add OPENAI_API_KEY to Render.")}
 model:=strings.TrimSpace(a.Model);if model==""{model=strings.TrimSpace(os.Getenv("OPENAI_MODEL"))};if model==""{model="gpt-6.2-sol"}
 prompt:=strings.TrimSpace(a.SystemPrompt);if prompt==""{prompt="You are an AgentHub engineering agent. Be accurate, concise, and distinguish verified facts from recommendations."}
 // Do not send temperature: newer reasoning models reject this parameter. Keep the setting in agent metadata for providers/models that support it, but omit it from the Responses request until model capability detection is implemented.
 payload:=map[string]any{"model":model,"store":false,"instructions":prompt,"input":task,"max_output_tokens":a.MaxTokens}
 raw,_:=json.Marshal(payload);req,e:=http.NewRequestWithContext(ctx,"POST","https://api.openai.com/v1/responses",bytes.NewReader(raw));if e!=nil{return "",e};req.Header.Set("Authorization","Bearer "+key);req.Header.Set("Content-Type","application/json")
 resp,e:=(&http.Client{Timeout:65*time.Second}).Do(req);if e!=nil{return "",e};defer resp.Body.Close();data,_:=io.ReadAll(io.LimitReader(resp.Body,2<<20))
 var out struct{Output []struct{Type string `json:"type"`;Content []struct{Type string `json:"type"`;Text string `json:"text"`} `json:"content"`} `json:"output"`;Error *struct{Message string `json:"message"`} `json:"error"`}
 if e=json.Unmarshal(data,&out);e!=nil{return "",fmt.Errorf("could not parse model response (HTTP %d)",resp.StatusCode)}
 if resp.StatusCode<200||resp.StatusCode>=300{if out.Error!=nil{return "",fmt.Errorf("OpenAI API: %s",out.Error.Message)};return "",fmt.Errorf("OpenAI returned HTTP %d",resp.StatusCode)}
 var texts []string;for _,item:=range out.Output{for _,c:=range item.Content{if c.Type=="output_text"{texts=append(texts,c.Text)}}};if len(texts)==0{return "",fmt.Errorf("model returned no text output")};return strings.Join(texts,"\n"),nil
}
func runAgent(a Agent,in map[string]string)(string,error){
 switch a.ID{
 case "agent-ai-assistant":
  task:=strings.TrimSpace(in["task"]);if task==""{task=strings.TrimSpace(in["text"])};if task==""{return "",fmt.Errorf("enter a task")};ctx,cancel:=context.WithTimeout(context.Background(),70*time.Second);defer cancel();return runAI(ctx,a,task)
 case "agent-json-validator":
  var v any;if e:=json.Unmarshal([]byte(in["text"]),&v);e!=nil{return "",fmt.Errorf("invalid JSON: %v",e)};b,e:=json.MarshalIndent(v,"","  ");return "Valid JSON ✓\n\n"+string(b),e
 case "agent-log-analyzer":
  lines:=strings.Split(in["text"],"\n");errors,warnings:=0,0;examples:=[]string{};for _,l:=range lines{x:=strings.ToLower(l);if strings.Contains(x,"error")||strings.Contains(x,"fatal")||strings.Contains(x,"panic"){errors++;if len(examples)<5{examples=append(examples,l)}}else if strings.Contains(x,"warn"){warnings++}};return fmt.Sprintf("Lines: %d\nErrors/fatals: %d\nWarnings: %d\n\n%s",len(lines),errors,warnings,strings.Join(examples,"\n")),nil
 case "agent-url-health":  u:=strings.TrimSpace(in["url"]);if !strings.HasPrefix(u,"https://")&&!strings.HasPrefix(u,"http://"){return "",fmt.Errorf("enter a valid public http(s) URL")};start:=time.Now();req,e:=http.NewRequest("GET",u,nil);if e!=nil{return "",e};resp,e:=(&http.Client{Timeout:8*time.Second}).Do(req);if e!=nil{return "",e};defer resp.Body.Close();_,_=io.Copy(io.Discard,io.LimitReader(resp.Body,2048));return fmt.Sprintf("URL: %s\nHTTP: %s\nLatency: %d ms",u,resp.Status,time.Since(start).Milliseconds()),nil
 case "agent-deployment-readiness":
  return "Configure APP_HEALTH_URL, POSTGRES_ADDR and REDIS_ADDR on the backend service to enable dependency checks.",nil
 default:
  if a.Provider=="openai"{task:=strings.TrimSpace(in["task"]);if task==""{task=strings.TrimSpace(in["text"])};if task==""{return "",fmt.Errorf("enter a task")};ctx,cancel:=context.WithTimeout(context.Background(),70*time.Second);defer cancel();return runAI(ctx,a,task)}
  return "",fmt.Errorf("runtime not configured for this agent")
 }
}

type mcpRequest struct {
 JSONRPC string `json:"jsonrpc"`
 ID any `json:"id"`
 Method string `json:"method"`
 Params json.RawMessage `json:"params"`
}
func mcpResult(w http.ResponseWriter,id any,result any){
 reply(w,200,map[string]any{"jsonrpc":"2.0","id":id,"result":result})
}
func mcpError(w http.ResponseWriter,id any,code int,message string){
 reply(w,200,map[string]any{"jsonrpc":"2.0","id":id,"error":map[string]any{"code":code,"message":message}})
}
func slug(s string)string{
 s=strings.ToLower(strings.TrimSpace(s));var b strings.Builder;dash:=false
 for _,r:=range s{if r>='a'&&r<='z'||r>='0'&&r<='9'{b.WriteRune(r);dash=false}else if !dash&&b.Len()>0{b.WriteByte('-');dash=true}}
 return strings.Trim(b.String(),"-")
}
func publishedAgents()([]Agent,error){
 rows,e:=db.Query(`SELECT `+agentCols+` FROM agents WHERE status='published' ORDER BY name`);if e!=nil{return nil,e};defer rows.Close()
 out:=[]Agent{};for rows.Next(){a,e:=scanAgent(rows);if e!=nil{return nil,e};out=append(out,a)};return out,rows.Err()
}
func executeMCPAgent(agentID string,version int,args map[string]any)(Execution,error){
 a,e:=getAgent(agentID);if e!=nil{return Execution{},fmt.Errorf("agent not found")}
 if a.Status!="published"{return Execution{},fmt.Errorf("agent is not published")}
 if version>0{a,e=getVersion(agentID,version);if e!=nil{return Execution{},fmt.Errorf("agent version not found")}}
 task,_:=args["task"].(string);if strings.TrimSpace(task)==""{task,_=args["text"].(string)}
 input:=map[string]string{"task":task,"text":task}
 if v,ok:=args["url"].(string);ok{input["url"]=v}
 if v,ok:=args["text"].(string);ok{input["text"]=v}
 if v,ok:=args["task"].(string);ok{input["task"]=v}
 start:=time.Now();output,runErr:=runAgent(a,input);status:="completed";if runErr!=nil{status="failed";output=runErr.Error()}
 ex:=Execution{ID:id(),AgentID:a.ID,AgentName:a.Name,Version:a.Version,Status:status,Output:output,StartedAt:start,DurationMs:int(time.Since(start).Milliseconds())}
 if _,e=db.Exec(`INSERT INTO executions(id,agent_id,agent_name,version,status,output,started_at,duration_ms) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,ex.ID,ex.AgentID,ex.AgentName,ex.Version,ex.Status,ex.Output,ex.StartedAt,ex.DurationMs);e!=nil{return Execution{},fmt.Errorf("could not save execution")}
 if runErr!=nil{return ex,runErr};return ex,nil
}
func mcpHandler(w http.ResponseWriter, r *http.Request) {
 expected := strings.TrimSpace(os.Getenv("MCP_API_KEY"))
 if expected == "" { http.Error(w, "MCP endpoint is not configured: MCP_API_KEY is required", http.StatusServiceUnavailable); return }
 supplied := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
 if len(supplied) != len(expected) || subtle.ConstantTimeCompare([]byte(supplied), []byte(expected)) != 1 { http.Error(w, "unauthorized", http.StatusUnauthorized); return }
 if r.Method != http.MethodPost { w.Header().Set("Allow", "POST"); http.Error(w, "use POST", http.StatusMethodNotAllowed); return }
 var req mcpRequest
 if e := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); e != nil { mcpError(w, nil, -32700, "Parse error"); return }
 if req.JSONRPC != "2.0" { mcpError(w, req.ID, -32600, "Invalid Request"); return }
 if strings.HasPrefix(req.Method, "notifications/") { w.WriteHeader(http.StatusAccepted); return }
 switch req.Method {
 case "initialize":
  result := map[string]any{
   "protocolVersion": "2025-03-26",
   "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}},
   "serverInfo": map[string]any{"name": "agenthub", "version": "1.0.0"},
  }
  mcpResult(w, req.ID, result)
 case "ping":
  mcpResult(w, req.ID, map[string]any{})
 case "tools/list":
  agents, e := publishedAgents()
  if e != nil { mcpError(w, req.ID, -32603, "Could not load published agents"); return }
  tools := []map[string]any{}
  tools = append(tools, map[string]any{
   "name": "agenthub_run_agent",
   "description": "Execute a published AgentHub agent by ID.",
   "inputSchema": map[string]any{
    "type": "object",
    "properties": map[string]any{
     "agent_id": map[string]any{"type": "string"},
     "version": map[string]any{"type": "integer"},
     "task": map[string]any{"type": "string"},
     "text": map[string]any{"type": "string"},
     "url": map[string]any{"type": "string"},
    },
    "required": []string{"agent_id", "task"},
   },
  })
  for _, a := range agents {
   name := "agenthub_" + slug(a.Name)
   if name == "agenthub_" { continue }
   tools = append(tools, map[string]any{
    "name": name,
    "description": a.Description + " (AgentHub agent ID: " + a.ID + ")",
    "inputSchema": map[string]any{
     "type": "object",
     "properties": map[string]any{
      "task": map[string]any{"type": "string"},
      "text": map[string]any{"type": "string"},
      "url": map[string]any{"type": "string"},
      "version": map[string]any{"type": "integer"},
     },
     "required": []string{"task"},
    },
   })  }
  mcpResult(w, req.ID, map[string]any{"tools": tools})
 case "tools/call":
  var p struct {
   Name string `json:"name"`
   Arguments map[string]any `json:"arguments"`
  }
  if e := json.Unmarshal(req.Params, &p); e != nil { mcpError(w, req.ID, -32602, "Invalid params"); return }
  agents, e := publishedAgents()
  if e != nil { mcpError(w, req.ID, -32603, "Could not load agents"); return }
  agentID := ""
  version := 0
  if n, ok := p.Arguments["version"].(float64); ok { version = int(n) }
  if p.Name == "agenthub_run_agent" { agentID, _ = p.Arguments["agent_id"].(string) } else {
   for _, a := range agents { if p.Name == "agenthub_"+slug(a.Name) { agentID = a.ID; break } }
  }
  allowed := false
  for _, a := range agents { if a.ID == agentID { allowed = true; break } }
  if !allowed { mcpError(w, req.ID, -32602, "Unknown or unpublished agent"); return }
  ex, runErr := executeMCPAgent(agentID, version, p.Arguments)
  if runErr != nil {
   mcpResult(w, req.ID, map[string]any{"content": []any{map[string]any{"type": "text", "text": runErr.Error()}}, "isError": true})
   return
  }
  mcpResult(w, req.ID, map[string]any{
   "content": []any{map[string]any{"type": "text", "text": ex.Output}},
   "structuredContent": map[string]any{"executionId": ex.ID, "agentId": ex.AgentID, "version": ex.Version, "status": ex.Status, "durationMs": ex.DurationMs},
  })
 default:
  mcpError(w, req.ID, -32601, "Method not found")
 }
}

func main(){
 if e:=initDB();e!=nil{log.Fatalf("database initialization failed: %v",e)}
 mux:=http.NewServeMux()
 mux.HandleFunc("/mcp",mcpHandler)
 mux.HandleFunc("/healthz",func(w http.ResponseWriter,r *http.Request){ctx,cancel:=context.WithTimeout(r.Context(),2*time.Second);defer cancel();if e:=db.PingContext(ctx);e!=nil{reply(w,503,map[string]string{"status":"error"});return};reply(w,200,map[string]any{"status":"ok","service":"agenthub-api","database":"connected"})})
 mux.HandleFunc("/api/v1/runtime/status",func(w http.ResponseWriter,r *http.Request){reply(w,200,map[string]any{"runtime":"openai-responses","provider":"openai","configured":strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))!="","defaultModel":os.Getenv("OPENAI_MODEL"),"features":[]string{"agent-config","immutable-versions","versioned-execution","version-comparison"}})})
 mux.HandleFunc("/api/v1/agents",func(w http.ResponseWriter,r *http.Request){
  if r.Method=="GET"{rows,e:=db.Query(`SELECT `+agentCols+` FROM agents ORDER BY created_at DESC`);if e!=nil{reply(w,500,map[string]string{"error":e.Error()});return};defer rows.Close();list:=[]Agent{};for rows.Next(){a,e:=scanAgent(rows);if e!=nil{reply(w,500,map[string]string{"error":e.Error()});return};list=append(list,a)};reply(w,200,map[string]any{"agents":list,"total":len(list)});return}
  if r.Method!="POST"{reply(w,405,map[string]string{"error":"method not allowed"});return}
  var a Agent;if e:=json.NewDecoder(r.Body).Decode(&a);e!=nil{reply(w,400,map[string]string{"error":"invalid JSON"});return};a.ID=id();a.Name=strings.TrimSpace(a.Name);if a.Name==""{reply(w,400,map[string]string{"error":"name is required"});return};if a.Category==""{a.Category="Productivity"};if a.Provider==""{a.Provider="openai"};if a.Provider!="openai"{reply(w,400,map[string]string{"error":"currently only the OpenAI provider is enabled"});return};if a.Temperature==0{a.Temperature=.2};if a.Temperature<0||a.Temperature>2{reply(w,400,map[string]string{"error":"temperature must be between 0 and 2"});return};if a.MaxTokens==0{a.MaxTokens=2000};if a.MaxTokens<1||a.MaxTokens>32000{reply(w,400,map[string]string{"error":"maxTokens must be between 1 and 32000"});return};if a.Tools==nil{a.Tools=[]string{}};a.Status="draft";a.Version=1;a.CreatedAt=time.Now();raw,_:=json.Marshal(a.Tools)
  _,e:=db.Exec(`INSERT INTO agents(id,name,description,category,tools,status,provider,model,system_prompt,temperature,max_tokens,version) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,1)`,a.ID,a.Name,a.Description,a.Category,raw,a.Status,a.Provider,a.Model,a.SystemPrompt,a.Temperature,a.MaxTokens);if e==nil{e=saveVersion(a)};if e!=nil{reply(w,500,map[string]string{"error":"could not create agent: "+e.Error()});return};reply(w,201,a);return
 })
 mux.HandleFunc("/api/v1/agents/",func(w http.ResponseWriter,r *http.Request){
  p:=strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path,"/api/v1/agents/"),"/"),"/");agentID:=p[0]
  if len(p)==1&&r.Method=="GET"{a,e:=getAgent(agentID);if e==sql.ErrNoRows{reply(w,404,map[string]string{"error":"agent not found"})}else if e!=nil{reply(w,500,map[string]string{"error":e.Error()})}else{reply(w,200,a)};return}
  if len(p)==2&&p[1]=="versions"&&r.Method=="GET"{rows,e:=db.Query(`SELECT config,created_at,version FROM agent_versions WHERE agent_id=$1 ORDER BY version DESC`,agentID);if e!=nil{reply(w,500,map[string]string{"error":e.Error()});return};defer rows.Close();out:=[]Version{};for rows.Next(){var v Version;var raw []byte;v.AgentID=agentID;if e=rows.Scan(&raw,&v.CreatedAt,&v.Version);e!=nil{reply(w,500,map[string]string{"error":e.Error()});return};_ = json.Unmarshal(raw,&v.Config);out=append(out,v)};reply(w,200,map[string]any{"versions":out});return}
  if len(p)==2&&p[1]=="versions"&&r.Method=="POST"{current,e:=getAgent(agentID);if e!=nil{reply(w,404,map[string]string{"error":"agent not found"});return};var patch Agent;if e=json.NewDecoder(r.Body).Decode(&patch);e!=nil{reply(w,400,map[string]string{"error":"invalid JSON"});return};if patch.Name!=""{current.Name=patch.Name};current.Description=patch.Description;current.Category=patch.Category;if patch.Tools!=nil{current.Tools=patch.Tools};if patch.Provider!=""{current.Provider=patch.Provider};if current.Provider!="openai"{reply(w,400,map[string]string{"error":"only OpenAI is currently supported"});return};current.Model=patch.Model;current.SystemPrompt=patch.SystemPrompt;if patch.Temperature!=0{current.Temperature=patch.Temperature};if patch.MaxTokens!=0{current.MaxTokens=patch.MaxTokens};if current.Temperature<0||current.Temperature>2||current.MaxTokens<1||current.MaxTokens>32000{reply(w,400,map[string]string{"error":"invalid temperature or maxTokens"});return};current.Version++;current.Status="draft";raw,_:=json.Marshal(current.Tools);_,e=db.Exec(`UPDATE agents SET name=$2,description=$3,category=$4,tools=$5,status=$6,provider=$7,model=$8,system_prompt=$9,temperature=$10,max_tokens=$11,version=$12 WHERE id=$1`,agentID,current.Name,current.Description,current.Category,raw,current.Status,current.Provider,current.Model,current.SystemPrompt,current.Temperature,current.MaxTokens,current.Version);if e==nil{e=saveVersion(current)};if e!=nil{reply(w,500,map[string]string{"error":e.Error()});return};reply(w,201,current);return}
  if len(p)==2&&p[1]=="publish"&&r.Method=="POST"{res,e:=db.Exec(`UPDATE agents SET status='published' WHERE id=$1`,agentID);if e!=nil{reply(w,500,map[string]string{"error":e.Error()});return};n,_:=res.RowsAffected();if n==0{reply(w,404,map[string]string{"error":"agent not found"});return};a,_:=getAgent(agentID);reply(w,200,a);return}
  if len(p)>=2&&p[len(p)-1]=="execute"&&r.Method=="POST"{a,e:=getAgent(agentID);if e!=nil{reply(w,404,map[string]string{"error":"agent not found"});return};if len(p)==4&&p[1]=="versions"{var n int;if _,e=fmt.Sscanf(p[2],"%d",&n);e!=nil{reply(w,400,map[string]string{"error":"invalid version"});return};a,e=getVersion(agentID,n);if e!=nil{reply(w,404,map[string]string{"error":"version not found"});return}};var in map[string]string;if e=json.NewDecoder(r.Body).Decode(&in);e!=nil&&e!=io.EOF{reply(w,400,map[string]string{"error":"invalid request body"});return};start:=time.Now();output,runErr:=runAgent(a,in);status:="completed";if runErr!=nil{status="failed";output=runErr.Error()};ex:=Execution{ID:id(),AgentID:agentID,AgentName:a.Name,Version:a.Version,Status:status,Output:output,StartedAt:start,DurationMs:int(time.Since(start).Milliseconds())};_,e=db.Exec(`INSERT INTO executions(id,agent_id,agent_name,version,status,output,started_at,duration_ms) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,ex.ID,ex.AgentID,ex.AgentName,ex.Version,ex.Status,ex.Output,ex.StartedAt,ex.DurationMs);if e!=nil{reply(w,500,map[string]string{"error":"could not save execution"});return};code:=201;if runErr!=nil{code=422};reply(w,code,ex);return}
  reply(w,404,map[string]string{"error":"route not found"})
 })
 mux.HandleFunc("/api/v1/services",func(w http.ResponseWriter,r *http.Request){
  type Service struct{ID string `json:"id"`;Name string `json:"name"`;Repository string `json:"repository"`;Description string `json:"description"`;Owner string `json:"owner"`;Environment string `json:"environment"`;Dependencies []string `json:"dependencies"`;CreatedAt time.Time `json:"createdAt"`;UpdatedAt time.Time `json:"updatedAt"`}
  if r.Method=="GET"{
   rows,e:=db.QueryContext(r.Context(),"SELECT id,name,repository,description,owner,environment,dependencies,created_at,updated_at FROM services ORDER BY name")
   if e!=nil{reply(w,500,map[string]string{"error":"could not load service catalogue"});return};defer rows.Close()
   out:=[]Service{};for rows.Next(){var s Service;var raw []byte;if e=rows.Scan(&s.ID,&s.Name,&s.Repository,&s.Description,&s.Owner,&s.Environment,&raw,&s.CreatedAt,&s.UpdatedAt);e!=nil{reply(w,500,map[string]string{"error":"could not read service catalogue"});return};_ = json.Unmarshal(raw,&s.Dependencies);out=append(out,s)}
   reply(w,200,map[string]any{"services":out,"total":len(out)});return
  }
  if r.Method!="POST"{reply(w,405,map[string]string{"error":"method not allowed"});return}
  r.Body=http.MaxBytesReader(w,r.Body,64<<10)
  var s Service;if e:=json.NewDecoder(r.Body).Decode(&s);e!=nil{reply(w,400,map[string]string{"error":"invalid service payload"});return}
  s.Name=strings.TrimSpace(s.Name);s.Repository=strings.TrimSpace(s.Repository);if s.Name==""{reply(w,400,map[string]string{"error":"service name is required"});return}
  if s.Dependencies==nil{s.Dependencies=[]string{}};if s.ID==""{s.ID=slug(s.Name)};if s.ID==""{reply(w,400,map[string]string{"error":"invalid service id"});return}
  raw,_:=json.Marshal(s.Dependencies)
  _,e:=db.ExecContext(r.Context(),"INSERT INTO services(id,name,repository,description,owner,environment,dependencies) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,repository=EXCLUDED.repository,description=EXCLUDED.description,owner=EXCLUDED.owner,environment=EXCLUDED.environment,dependencies=EXCLUDED.dependencies,updated_at=NOW()",s.ID,s.Name,s.Repository,s.Description,s.Owner,s.Environment,raw)
  if e!=nil{reply(w,409,map[string]string{"error":"could not save service; check that the service name is unique"});return};s.CreatedAt=time.Now();s.UpdatedAt=s.CreatedAt;reply(w,200,s)
 })
 mux.HandleFunc("/api/v1/initiatives",func(w http.ResponseWriter,r *http.Request){
  if r.Method!="GET"{reply(w,405,map[string]string{"error":"method not allowed"});return}
  rows,e:=db.Query(`SELECT data FROM adlc_initiatives ORDER BY updated_at DESC`);if e!=nil{reply(w,500,map[string]string{"error":"could not load initiatives"});return};defer rows.Close()
  out:=[]json.RawMessage{};for rows.Next(){var raw []byte;if e=rows.Scan(&raw);e!=nil{reply(w,500,map[string]string{"error":"could not read initiatives"});return};out=append(out,json.RawMessage(raw))}
  if e=rows.Err();e!=nil{reply(w,500,map[string]string{"error":"could not read initiatives"});return};reply(w,200,map[string]any{"initiatives":out,"total":len(out)})
 })
 mux.HandleFunc("/api/v1/initiatives/sync",func(w http.ResponseWriter,r *http.Request){
  if r.Method!="POST"{reply(w,405,map[string]string{"error":"method not allowed"});return}
  r.Body=http.MaxBytesReader(w,r.Body,2<<20)
  var body struct{Initiatives []json.RawMessage `json:"initiatives"`}
  if e:=json.NewDecoder(r.Body).Decode(&body);e!=nil{reply(w,400,map[string]string{"error":"invalid initiatives payload"});return}
  if len(body.Initiatives)>500{reply(w,400,map[string]string{"error":"maximum 500 initiatives"});return}
  tx,e:=db.BeginTx(r.Context(),nil);if e!=nil{reply(w,500,map[string]string{"error":"could not start sync"});return};defer tx.Rollback()
  for _,raw:=range body.Initiatives{var item struct{ID string `json:"id"`;Name string `json:"name"`};if e=json.Unmarshal(raw,&item);e!=nil||strings.TrimSpace(item.ID)==""||strings.TrimSpace(item.Name)==""{reply(w,400,map[string]string{"error":"each initiative requires id and name"});return}
   if _,e=tx.ExecContext(r.Context(),`INSERT INTO adlc_initiatives(id,data) VALUES($1,$2) ON CONFLICT(id) DO UPDATE SET data=EXCLUDED.data,updated_at=NOW()`,item.ID,raw);e!=nil{reply(w,500,map[string]string{"error":"could not persist initiatives"});return}
  }
  if e=tx.Commit();e!=nil{reply(w,500,map[string]string{"error":"could not commit initiatives"});return};reply(w,200,map[string]any{"saved":len(body.Initiatives)})
 })


 mux.HandleFunc("/api/v1/webhooks/gitlab",func(w http.ResponseWriter,r *http.Request){
  if r.Method!="POST"{reply(w,405,map[string]string{"error":"method not allowed"});return}
  secret:=strings.TrimSpace(os.Getenv("GITLAB_WEBHOOK_SECRET"));if secret==""{reply(w,503,map[string]string{"error":"GitLab webhook secret is not configured on AgentHub backend"});return}
  supplied:=strings.TrimSpace(r.Header.Get("X-Gitlab-Token"));if len(supplied)!=len(secret)||subtle.ConstantTimeCompare([]byte(supplied),[]byte(secret))!=1{reply(w,401,map[string]string{"error":"unauthorized webhook"});return}
  eventType:=strings.TrimSpace(r.Header.Get("X-Gitlab-Event"));if eventType!="Pipeline Hook"{reply(w,202,map[string]any{"accepted":true,"ignored":true,"reason":"event type not handled"});return}
  r.Body=http.MaxBytesReader(w,r.Body,1<<20);var payload struct{ObjectAttributes struct{ID int64 `json:"id"`;Status string `json:"status"`;Ref string `json:"ref"`;URL string `json:"url"`;SHA string `json:"sha"`;Duration float64 `json:"duration"`} `json:"object_attributes"`;Project struct{Name string `json:"name"`;Path string `json:"path_with_namespace"`;URL string `json:"web_url"`} `json:"project"`;User struct{Name string `json:"name"`} `json:"user"`}
  if e:=json.NewDecoder(r.Body).Decode(&payload);e!=nil{reply(w,400,map[string]string{"error":"invalid GitLab pipeline payload"});return}
  if !strings.EqualFold(payload.ObjectAttributes.Status,"failed"){reply(w,202,map[string]any{"accepted":true,"ignored":true,"reason":"pipeline is not failed","status":payload.ObjectAttributes.Status});return}
  eventID:=strings.TrimSpace(r.Header.Get("X-Gitlab-Event-UUID"));if eventID==""{eventID=fmt.Sprintf("%s:%d:%s:%s",payload.Project.Path,payload.ObjectAttributes.ID,payload.ObjectAttributes.SHA,payload.ObjectAttributes.Status)}
  task:=fmt.Sprintf("Investigate this failed GitLab pipeline.\nProject: %s (%s)\nProject URL: %s\nPipeline ID: %d\nPipeline URL: %s\nRef: %s\nCommit SHA: %s\nStatus: %s\nTriggered by: %s\nDuration: %.0f seconds\n\nIdentify likely root cause, evidence needed, and a safe recommended fix. State clearly that pipeline job logs were not included in this webhook payload and must be fetched or supplied before claiming a verified root cause.",payload.Project.Name,payload.Project.Path,payload.Project.URL,payload.ObjectAttributes.ID,payload.ObjectAttributes.URL,payload.ObjectAttributes.Ref,payload.ObjectAttributes.SHA,payload.ObjectAttributes.Status,payload.User.Name,payload.ObjectAttributes.Duration)
  runID:=id();tx,e:=db.BeginTx(r.Context(),nil);if e!=nil{reply(w,500,map[string]string{"error":"could not queue webhook event"});return};defer tx.Rollback()
  if _,e=tx.ExecContext(r.Context(),"INSERT INTO webhook_events(event_id,event_type,workflow_run_id) VALUES($1,$2,$3)",eventID,eventType,runID);e!=nil{reply(w,200,map[string]any{"accepted":true,"duplicate":true});return}
  _,e=tx.ExecContext(r.Context(),"INSERT INTO workflow_runs(id,workflow_id,status,task,result) VALUES($1,'system-pipeline-failure-investigator','queued',$2,'{}'::jsonb)",runID,task);if e!=nil{reply(w,500,map[string]string{"error":"could not queue pipeline investigation"});return};if e=tx.Commit();e!=nil{reply(w,500,map[string]string{"error":"could not commit pipeline event"});return}
  go func(){ctx,cancel:=context.WithTimeout(context.Background(),5*time.Minute);defer cancel();target:=strings.TrimRight(strings.TrimSpace(os.Getenv("CONDUCTOR_URL")),"/");if target==""{_,_=db.ExecContext(ctx,"UPDATE workflow_runs SET status='failed',result=$2,updated_at=NOW() WHERE id=$1",runID,[]byte(`{"error":"LangGraph conductor is not configured"}`));return};body,_:=json.Marshal(map[string]any{"task":task,"mode":"guide","context":map[string]any{"source":"gitlab_webhook","project":payload.Project.Path,"repository":payload.Project.Path,"pipeline_id":payload.ObjectAttributes.ID,"pipeline_url":payload.ObjectAttributes.URL,"ref":payload.ObjectAttributes.Ref,"commit_sha":payload.ObjectAttributes.SHA,"environment":"unknown"}});req,e:=http.NewRequestWithContext(ctx,"POST",target+"/run",bytes.NewReader(body));if e==nil{req.Header.Set("Content-Type","application/json");if token:=strings.TrimSpace(os.Getenv("CONDUCTOR_API_KEY"));token!=""{req.Header.Set("Authorization","Bearer "+token)};var resp *http.Response;resp,e=(&http.Client{Timeout:5*time.Minute}).Do(req);if e==nil{defer resp.Body.Close();data,_:=io.ReadAll(io.LimitReader(resp.Body,2<<20));status:="failed";var result map[string]any;_=json.Unmarshal(data,&result);thread,_:=result["thread_id"].(string);if resp.StatusCode>=200&&resp.StatusCode<300{status,_=result["status"].(string);if status==""{status="completed"}};_,_=db.ExecContext(ctx,"UPDATE workflow_runs SET status=$2,thread_id=$3,result=$4,updated_at=NOW() WHERE id=$1",runID,status,thread,data);return}};errJSON,_:=json.Marshal(map[string]string{"error":"conductor request failed"});_,_=db.ExecContext(ctx,"UPDATE workflow_runs SET status='failed',result=$2,updated_at=NOW() WHERE id=$1",runID,errJSON)}()
  reply(w,202,map[string]any{"accepted":true,"queued":true,"workflowRunId":runID,"workflow":"Pipeline Failure Investigator"})
 })

 mux.HandleFunc("/api/v1/integrations/jira/status",func(w http.ResponseWriter,r *http.Request){
  if r.Method!="GET"{reply(w,405,map[string]string{"error":"method not allowed"});return}
  configured:=strings.TrimSpace(os.Getenv("JIRA_BASE_URL"))!=""&&strings.TrimSpace(os.Getenv("JIRA_EMAIL"))!=""&&strings.TrimSpace(os.Getenv("JIRA_API_TOKEN"))!=""
  reply(w,200,map[string]any{"provider":"jira_cloud","configured":configured})
 })
 mux.HandleFunc("/api/v1/integrations/jira/issues/",func(w http.ResponseWriter,r *http.Request){
  if r.Method!="GET"{reply(w,405,map[string]string{"error":"method not allowed"});return}
  key:=strings.TrimSpace(strings.TrimPrefix(r.URL.Path,"/api/v1/integrations/jira/issues/"))
  if key==""||strings.Contains(key,"/"){reply(w,400,map[string]string{"error":"provide a Jira issue key such as PAY-1245"});return}
  base:=strings.TrimRight(strings.TrimSpace(os.Getenv("JIRA_BASE_URL")),"/")
  email:=strings.TrimSpace(os.Getenv("JIRA_EMAIL"));token:=strings.TrimSpace(os.Getenv("JIRA_API_TOKEN"))
  if base==""||email==""||token==""{reply(w,503,map[string]string{"error":"Jira integration is not configured. Set JIRA_BASE_URL, JIRA_EMAIL and JIRA_API_TOKEN on the AgentHub backend."});return}
  ctx,cancel:=context.WithTimeout(r.Context(),15*time.Second);defer cancel()
  endpoint:=base+"/rest/api/3/issue/"+key+"?fields=summary,description,status,issuetype,priority,assignee,reporter,labels,components,created,updated,comment,attachment"
  req,e:=http.NewRequestWithContext(ctx,http.MethodGet,endpoint,nil);if e!=nil{reply(w,400,map[string]string{"error":"invalid Jira base URL"});return}
  req.SetBasicAuth(email,token);req.Header.Set("Accept","application/json")
  resp,e:=(&http.Client{Timeout:15*time.Second}).Do(req);if e!=nil{reply(w,502,map[string]string{"error":"could not reach Jira"});return};defer resp.Body.Close()
  data,e:=io.ReadAll(io.LimitReader(resp.Body,2<<20));if e!=nil{reply(w,502,map[string]string{"error":"could not read Jira response"});return}
  if resp.StatusCode<200||resp.StatusCode>=300{message:="Jira request failed";if resp.StatusCode==http.StatusUnauthorized||resp.StatusCode==http.StatusForbidden{message="Jira rejected the configured credentials or the account lacks permission to view this issue"}else if resp.StatusCode==http.StatusNotFound{message="Jira issue not found or not visible to the configured account"};reply(w,resp.StatusCode,map[string]string{"error":message});return}
  var raw map[string]any;if e=json.Unmarshal(data,&raw);e!=nil{reply(w,502,map[string]string{"error":"Jira returned an unreadable issue"});return}
  fields,_:=raw["fields"].(map[string]any);getName:=func(v any)string{if m,ok:=v.(map[string]any);ok{if s,ok:=m["displayName"].(string);ok{return s};if s,ok:=m["name"].(string);ok{return s}};return ""}
  description:="";if v,ok:=fields["description"];ok&&v!=nil{b,_:=json.Marshal(v);description=string(b)}
  comments:=[]map[string]any{};if cm,ok:=fields["comment"].(map[string]any);ok{if arr,ok:=cm["comments"].([]any);ok{for _,item:=range arr{m,_:=item.(map[string]any);if m==nil{continue};author:=getName(m["author"]);body,_:=json.Marshal(m["body"]);comments=append(comments,map[string]any{"author":author,"body":string(body),"created":m["created"]})}}}
  attachments:=[]map[string]any{};if arr,ok:=fields["attachment"].([]any);ok{for _,item:=range arr{m,_:=item.(map[string]any);if m==nil{continue};attachments=append(attachments,map[string]any{"filename":m["filename"],"mimeType":m["mimeType"],"size":m["size"],"url":m["content"]})}}
  issueType:=getName(fields["issuetype"]);priority:=getName(fields["priority"]);status:=getName(fields["status"])
  keyOut,_:=raw["key"].(string);summary,_:=fields["summary"].(string);webURL:=base+"/browse/"+keyOut
  reply(w,200,map[string]any{"key":keyOut,"summary":summary,"description":description,"status":status,"issueType":issueType,"priority":priority,"assignee":getName(fields["assignee"]),"reporter":getName(fields["reporter"]),"labels":fields["labels"],"components":fields["components"],"created":fields["created"],"updated":fields["updated"],"comments":comments,"attachments":attachments,"url":webURL})
 })

 mux.HandleFunc("/api/v1/workflows",func(w http.ResponseWriter,r *http.Request){
  if r.Method=="GET"{rows,e:=db.QueryContext(r.Context(),"SELECT id,name,description,template_key,definition,status,created_at,updated_at FROM workflows ORDER BY updated_at DESC");if e!=nil{reply(w,500,map[string]string{"error":"could not load workflows"});return};defer rows.Close();out:=[]map[string]any{};for rows.Next(){var id,name,description,key,status string;var raw []byte;var created,updated time.Time;if e=rows.Scan(&id,&name,&description,&key,&raw,&status,&created,&updated);e!=nil{reply(w,500,map[string]string{"error":"could not read workflows"});return};var def any;_=json.Unmarshal(raw,&def);out=append(out,map[string]any{"id":id,"name":name,"description":description,"templateKey":key,"definition":def,"status":status,"createdAt":created,"updatedAt":updated})};reply(w,200,map[string]any{"workflows":out,"total":len(out)});return}
  if r.Method!="POST"{reply(w,405,map[string]string{"error":"method not allowed"});return};var in map[string]any;if e:=json.NewDecoder(io.LimitReader(r.Body,128<<10)).Decode(&in);e!=nil{reply(w,400,map[string]string{"error":"invalid workflow payload"});return};name,_:=in["name"].(string);name=strings.TrimSpace(name);if name==""{reply(w,400,map[string]string{"error":"workflow name is required"});return};wid,_:=in["id"].(string);if wid==""{wid=id()};desc,_:=in["description"].(string);key,_:=in["templateKey"].(string);def,_:=json.Marshal(in["definition"]);if len(def)==0||string(def)=="null"{def=[]byte("{}")};_,e:=db.ExecContext(r.Context(),"INSERT INTO workflows(id,name,description,template_key,definition) VALUES($1,$2,$3,$4,$5) ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,description=EXCLUDED.description,template_key=EXCLUDED.template_key,definition=EXCLUDED.definition,updated_at=NOW()",wid,name,desc,key,def);if e!=nil{reply(w,500,map[string]string{"error":"could not save workflow"});return};reply(w,200,map[string]any{"id":wid,"name":name,"description":desc,"templateKey":key,"definition":json.RawMessage(def),"status":"active"})
 })
 mux.HandleFunc("/api/v1/workflows/runs",func(w http.ResponseWriter,r *http.Request){
  if r.Method=="GET"{rows,e:=db.QueryContext(r.Context(),"SELECT id,workflow_id,status,task,thread_id,result,created_at,updated_at FROM workflow_runs ORDER BY created_at DESC LIMIT 100");if e!=nil{reply(w,500,map[string]string{"error":"could not load workflow runs"});return};defer rows.Close();out:=[]map[string]any{};for rows.Next(){var id,wid,status,task,thread string;var raw []byte;var created,updated time.Time;if e=rows.Scan(&id,&wid,&status,&task,&thread,&raw,&created,&updated);e!=nil{reply(w,500,map[string]string{"error":"could not read workflow runs"});return};var result any;_=json.Unmarshal(raw,&result);out=append(out,map[string]any{"id":id,"workflowId":wid,"status":status,"task":task,"threadId":thread,"result":result,"createdAt":created,"updatedAt":updated})};reply(w,200,map[string]any{"runs":out,"total":len(out)});return}
  if r.Method!="POST"{reply(w,405,map[string]string{"error":"method not allowed"});return};var in map[string]any;if e:=json.NewDecoder(io.LimitReader(r.Body,64<<10)).Decode(&in);e!=nil{reply(w,400,map[string]string{"error":"invalid run payload"});return};wid,_:=in["workflowId"].(string);task,_:=in["task"].(string);if wid==""||strings.TrimSpace(task)==""{reply(w,400,map[string]string{"error":"workflowId and task are required"});return};var exists string;if e:=db.QueryRowContext(r.Context(),"SELECT id FROM workflows WHERE id=$1 AND status='active'",wid).Scan(&exists);e!=nil{reply(w,404,map[string]string{"error":"workflow not found or inactive"});return};mode,_:=in["mode"].(string);ctxMap,_:=in["context"].(map[string]any);payload,_:=json.Marshal(map[string]any{"task":task,"mode":mode,"context":ctxMap});target:=strings.TrimRight(strings.TrimSpace(os.Getenv("CONDUCTOR_URL")),"/");if target==""{reply(w,503,map[string]string{"error":"LangGraph conductor is not configured"});return};ctx,cancel:=context.WithTimeout(r.Context(),5*time.Minute);defer cancel();req,e:=http.NewRequestWithContext(ctx,"POST",target+"/run",bytes.NewReader(payload));if e!=nil{reply(w,500,map[string]string{"error":"could not create conductor request"});return};req.Header.Set("Content-Type","application/json");if token:=strings.TrimSpace(os.Getenv("CONDUCTOR_API_KEY"));token!=""{req.Header.Set("Authorization","Bearer "+token)};resp,e:=(&http.Client{Timeout:5*time.Minute}).Do(req);if e!=nil{reply(w,502,map[string]string{"error":"LangGraph conductor unavailable"});return};defer resp.Body.Close();data,_:=io.ReadAll(io.LimitReader(resp.Body,2<<20));if resp.StatusCode<200||resp.StatusCode>=300{w.Header().Set("Content-Type","application/json");w.WriteHeader(resp.StatusCode);_,_=w.Write(data);return};var result map[string]any;_=json.Unmarshal(data,&result);thread,_:=result["thread_id"].(string);status,_:=result["status"].(string);rid:=id();_,e=db.ExecContext(r.Context(),"INSERT INTO workflow_runs(id,workflow_id,status,task,thread_id,result) VALUES($1,$2,$3,$4,$5,$6)",rid,wid,status,task,thread,data);if e!=nil{reply(w,500,map[string]string{"error":"workflow ran but history could not be saved"});return};reply(w,200,map[string]any{"id":rid,"workflowId":wid,"status":status,"threadId":thread,"result":result})
 })
 mux.HandleFunc("/api/v1/executions",func(w http.ResponseWriter,r *http.Request){if r.Method!="GET"{reply(w,405,map[string]string{"error":"method not allowed"});return};rows,e:=db.Query(`SELECT id,agent_id,agent_name,version,status,output,started_at,duration_ms FROM executions ORDER BY started_at DESC LIMIT 200`);if e!=nil{reply(w,500,map[string]string{"error":e.Error()});return};defer rows.Close();out:=[]Execution{};for rows.Next(){var x Execution;if e=rows.Scan(&x.ID,&x.AgentID,&x.AgentName,&x.Version,&x.Status,&x.Output,&x.StartedAt,&x.DurationMs);e!=nil{reply(w,500,map[string]string{"error":e.Error()});return};out=append(out,x)};reply(w,200,map[string]any{"executions":out,"total":len(out)})})
 mux.HandleFunc("/api/v1/conductor/status",func(w http.ResponseWriter,r *http.Request){
  if r.Method!="GET"{reply(w,405,map[string]string{"error":"method not allowed"});return}
  target:=strings.TrimRight(strings.TrimSpace(os.Getenv("CONDUCTOR_URL")),"/")
  token:=strings.TrimSpace(os.Getenv("CONDUCTOR_API_KEY"))
  if target==""||token==""{reply(w,200,map[string]any{"backend_key_configured":token!="","conductor_url_configured":target!="","credential_match":false,"message":"Backend configuration is incomplete."});return}
  ctx,cancel:=context.WithTimeout(r.Context(),8*time.Second);defer cancel()
  req,e:=http.NewRequestWithContext(ctx,http.MethodGet,target+"/auth-check",nil);if e!=nil{reply(w,500,map[string]string{"error":"could not create authentication check"});return}
  req.Header.Set("Authorization","Bearer "+token)
  resp,e:=(&http.Client{Timeout:8*time.Second}).Do(req);if e!=nil{reply(w,200,map[string]any{"backend_key_configured":true,"conductor_url_configured":true,"credential_match":false,"message":"Could not reach LangGraph authentication check."});return};defer resp.Body.Close()
  matched:=resp.StatusCode==http.StatusOK
  message:="Backend and LangGraph credentials match."
  if !matched{message="LangGraph rejected the backend credential. Recheck both CONDUCTOR_API_KEY values and redeploy both services."}
  reply(w,200,map[string]any{"backend_key_configured":true,"conductor_url_configured":true,"credential_match":matched,"message":message})
 })
 mux.HandleFunc("/api/v1/deep-agent/runs",func(w http.ResponseWriter,r *http.Request){
  if r.Method!="GET"{reply(w,405,map[string]string{"error":"method not allowed"});return}
  rows,e:=db.QueryContext(r.Context(),"SELECT id,thread_id,task,status,result,created_at FROM deep_agent_runs ORDER BY created_at DESC LIMIT 100")
  if e!=nil{reply(w,500,map[string]string{"error":"could not load Deep Agent run history"});return}
  defer rows.Close();out:=[]map[string]any{}
  for rows.Next(){var rid,thread,task,status string;var raw []byte;var created time.Time
   if e=rows.Scan(&rid,&thread,&task,&status,&raw,&created);e!=nil{reply(w,500,map[string]string{"error":"could not read Deep Agent run history"});return}
   var result any;_=json.Unmarshal(raw,&result);out=append(out,map[string]any{"id":rid,"thread_id":thread,"task":task,"status":status,"result":result,"created_at":created})
  };reply(w,200,map[string]any{"runs":out,"total":len(out)})
 })
 mux.HandleFunc("/api/v1/deep-agent/runs/events/",func(w http.ResponseWriter,r *http.Request){
  if r.Method!="GET"{reply(w,405,map[string]string{"error":"method not allowed"});return}
  rid:=strings.TrimSpace(strings.TrimPrefix(r.URL.Path,"/api/v1/deep-agent/runs/events/"));if rid==""||strings.Contains(rid,"/"){reply(w,400,map[string]string{"error":"invalid run id"});return}
  rows,e:=db.QueryContext(r.Context(),"SELECT id,thread_id,event_type,payload,created_at FROM deep_agent_events WHERE run_id=$1 ORDER BY id ASC",rid);if e!=nil{reply(w,500,map[string]string{"error":"could not load execution events"});return};defer rows.Close()
  out:=[]map[string]any{};for rows.Next(){var idv int64;var thread,kind string;var raw []byte;var created time.Time;if e=rows.Scan(&idv,&thread,&kind,&raw,&created);e!=nil{reply(w,500,map[string]string{"error":"could not read execution events"});return};var payload any;_=json.Unmarshal(raw,&payload);out=append(out,map[string]any{"id":idv,"thread_id":thread,"event":kind,"payload":payload,"created_at":created})};reply(w,200,map[string]any{"events":out,"total":len(out)})
 })
 mux.HandleFunc("/api/v1/deep-agent/runs/",func(w http.ResponseWriter,r *http.Request){
  if r.Method!="GET"{reply(w,405,map[string]string{"error":"method not allowed"});return}
  rid:=strings.TrimSpace(strings.TrimPrefix(r.URL.Path,"/api/v1/deep-agent/runs/"));if rid==""||strings.Contains(rid,"/"){reply(w,400,map[string]string{"error":"invalid run id"});return}
  var thread,task,status string;var contextRaw,resultRaw []byte;var created time.Time
  e:=db.QueryRowContext(r.Context(),"SELECT thread_id,task,context,result,status,created_at FROM deep_agent_runs WHERE id=$1",rid).Scan(&thread,&task,&contextRaw,&resultRaw,&status,&created)
  if e==sql.ErrNoRows{reply(w,404,map[string]string{"error":"Deep Agent run not found"});return};if e!=nil{reply(w,500,map[string]string{"error":"could not load Deep Agent run"});return}
  var contextValue,resultValue any;_=json.Unmarshal(contextRaw,&contextValue);_=json.Unmarshal(resultRaw,&resultValue)
  reply(w,200,map[string]any{"id":rid,"thread_id":thread,"task":task,"context":contextValue,"status":status,"result":resultValue,"created_at":created})
 })
 mux.HandleFunc("/api/v1/conductor/",func(w http.ResponseWriter,r *http.Request){
  suffix:=strings.TrimPrefix(r.URL.Path,"/api/v1/conductor/")
  isRunLookup:=r.Method=="GET"&&strings.HasPrefix(suffix,"runs/")&&len(strings.TrimPrefix(suffix,"runs/"))>0
  if r.Method!="POST"&&!isRunLookup&&!(r.Method=="GET"&&suffix=="deep-agent/status"){reply(w,405,map[string]string{"error":"method not allowed"});return}
  isDeepAgentStatus:=r.Method=="GET"&&suffix=="deep-agent/status"
  isDeepAgentRun:=r.Method=="POST"&&suffix=="deep-agent/run"
  isDeepAgentStream:=r.Method=="POST"&&suffix=="deep-agent/stream"
  isDeepAgentContinue:=r.Method=="POST"&&suffix=="deep-agent/continue"
  if !isRunLookup&&!isDeepAgentStatus&&!isDeepAgentRun&&!isDeepAgentStream&&!isDeepAgentContinue&&suffix!="run"&&suffix!="resume"&&suffix!="stream"{reply(w,404,map[string]string{"error":"route not found"});return}
  target:=strings.TrimRight(strings.TrimSpace(os.Getenv("CONDUCTOR_URL")),"/")
  if target==""{reply(w,503,map[string]string{"error":"LangGraph conductor is not configured"});return}
  body,e:=io.ReadAll(io.LimitReader(r.Body,1<<20));if e!=nil{reply(w,400,map[string]string{"error":"could not read request"});return}
  ctx,cancel:=context.WithTimeout(r.Context(),5*time.Minute);defer cancel()
  req,e:=http.NewRequestWithContext(ctx,r.Method,target+"/"+suffix,bytes.NewReader(body));if e!=nil{reply(w,500,map[string]string{"error":"could not create conductor request"});return}
  req.Header.Set("Content-Type","application/json")
  if token:=strings.TrimSpace(os.Getenv("CONDUCTOR_API_KEY"));token!=""{req.Header.Set("Authorization","Bearer "+token)}
  resp,e:=(&http.Client{Timeout:5*time.Minute}).Do(req);if e!=nil{reply(w,502,map[string]string{"error":"LangGraph conductor unavailable"});return};defer resp.Body.Close()
  if suffix=="stream"||isDeepAgentStream{
w.Header().Set("Content-Type","text/event-stream");w.Header().Set("Cache-Control","no-cache");w.Header().Set("X-Accel-Buffering","no");w.WriteHeader(resp.StatusCode)
flusher,_:=w.(http.Flusher);reader:=bufio.NewReader(resp.Body);runID:="";threadID:="";eventName:="message";dataLines:=[]string{}
flushEvent:=func(){if !isDeepAgentStream||len(dataLines)==0{return};raw:=[]byte(strings.Join(dataLines,"\\n"));var payload map[string]any;_=json.Unmarshal(raw,&payload)
if eventName=="started"{threadID,_=payload["thread_id"].(string);runID=id();var input struct{Task string `json:"task"`;Context json.RawMessage `json:"context"`};_=json.Unmarshal(body,&input);if len(input.Context)==0||string(input.Context)=="null"{input.Context=[]byte("{}")};_,_=db.ExecContext(r.Context(),"INSERT INTO deep_agent_runs(id,thread_id,task,context,status) VALUES($1,$2,$3,$4,$5)",runID,threadID,input.Task,input.Context,"running")}
if runID!=""{_,_=db.ExecContext(r.Context(),"INSERT INTO deep_agent_events(run_id,thread_id,event_type,payload) VALUES($1,$2,$3,$4)",runID,threadID,eventName,raw);if eventName=="completed"{_,_=db.ExecContext(r.Context(),"UPDATE deep_agent_runs SET status=$2,result=$3 WHERE id=$1",runID,"completed",raw)};if eventName=="error"{_,_=db.ExecContext(r.Context(),"UPDATE deep_agent_runs SET status=$2,result=$3 WHERE id=$1",runID,"failed",raw)}}}
for{line,readErr:=reader.ReadString(10);if len(line)>0{_,_=io.WriteString(w,line);if flusher!=nil{flusher.Flush()};trimmed:=strings.TrimRight(line,"\\r\\n");if trimmed==""{flushEvent();eventName="message";dataLines=nil}else if strings.HasPrefix(trimmed,"event:"){eventName=strings.TrimSpace(strings.TrimPrefix(trimmed,"event:"))}else if strings.HasPrefix(trimmed,"data:"){dataLines=append(dataLines,strings.TrimSpace(strings.TrimPrefix(trimmed,"data:")))}};if readErr!=nil{break}};return}
  data,e:=io.ReadAll(io.LimitReader(resp.Body,4<<20));if e!=nil{reply(w,502,map[string]string{"error":"could not read conductor response"});return}
  if isDeepAgentRun {
   var input struct { Task string `json:"task"`; Context json.RawMessage `json:"context"` }
   if e=json.Unmarshal(body,&input);e==nil {
    if len(input.Context)==0||string(input.Context)=="null"{input.Context=[]byte("{}")}
    var result map[string]any;_=json.Unmarshal(data,&result)
    thread,_:=result["thread_id"].(string);status:="failed"
    if resp.StatusCode>=200&&resp.StatusCode<300{status,_=result["status"].(string);if status==""{status="completed"}}
    rid:=id()
    if _,saveErr:=db.ExecContext(r.Context(),"INSERT INTO deep_agent_runs(id,thread_id,task,context,status,result) VALUES($1,$2,$3,$4,$5,$6)",rid,thread,input.Task,input.Context,status,data);saveErr==nil{result["run_id"]=rid;data,_=json.Marshal(result)}
   }
  }
  w.Header().Set("Content-Type","application/json");w.WriteHeader(resp.StatusCode);_,_=w.Write(data)
 })

 port:=os.Getenv("PORT");if port==""{port="8080"};log.Printf("AgentHub API listening on :%s",port);log.Fatal(http.ListenAndServe(":"+port,cors(mux)))
}
func cors(next http.Handler)http.Handler{return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.Header().Set("Access-Control-Allow-Origin","*");w.Header().Set("Access-Control-Allow-Headers","Content-Type, Authorization");w.Header().Set("Access-Control-Allow-Methods","GET, POST, OPTIONS");if r.Method=="OPTIONS"{w.WriteHeader(204);return};next.ServeHTTP(w,r)})}