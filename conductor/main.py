import asyncio, json, os, secrets, sqlite3, uuid
from typing import TypedDict, Any
import httpx
from fastapi import FastAPI, Header, HTTPException
from fastapi.responses import StreamingResponse
from pydantic import BaseModel, Field
from langgraph.graph import StateGraph, END
from langgraph.types import interrupt, Command
from langgraph.checkpoint.sqlite.aio import AsyncSqliteSaver
from langgraph.checkpoint.postgres.aio import AsyncPostgresSaver
from langchain_openai import ChatOpenAI
from deepagents import create_deep_agent

AGENTHUB_API = os.getenv("AGENTHUB_API", "https://agenthub-api-gaiw.onrender.com").rstrip("/")
OPENAI_MODEL = os.getenv("OPENAI_MODEL", "gpt-4.1-mini")
API_KEY = os.getenv("CONDUCTOR_API_KEY", "")
CHECKPOINT_PATH = os.getenv("CHECKPOINT_PATH", "/tmp/agenthub-conductor.sqlite")
app = FastAPI(title="AgentHub LangGraph Conductor", version="0.2.0")
checkpointer = None
checkpointer_context = None
conductor = None
deep_agent_runtime = None

class RunRequest(BaseModel):
    task: str = Field(min_length=5, max_length=12000)
    mode: str = Field(default="guide", pattern="^(just|guide|control)$")
    context: dict[str, Any] = Field(default_factory=dict)
class DeepAgentRunRequest(BaseModel):
    task: str = Field(min_length=5, max_length=12000)
    context: dict[str, Any] = Field(default_factory=dict)

class ResumeRequest(BaseModel):
    thread_id: str
    approved: bool
    comment: str = ""
class State(TypedDict, total=False):
    task: str
    agents: list[dict[str, Any]]
    plan: list[dict[str, str]]
    results: list[dict[str, Any]]
    summary: str
    approved: bool
    approval_comment: str

def auth(authorization: str | None):
    if not API_KEY:
        raise HTTPException(status_code=503, detail="CONDUCTOR_API_KEY is not configured")
    supplied=(authorization or "").removeprefix("Bearer ").strip()
    if not secrets.compare_digest(supplied,API_KEY):
        raise HTTPException(status_code=401,detail="unauthorized")

def classify_intent(task: str) -> dict[str, str]:
    text = task.lower()
    patterns = {
        "incident": ["incident", "outage", "production issue", "service down", "root cause"],
        "mr_review": ["merge request", "pull request", "mr review", "code review"],
        "deployment_readiness": ["deployment readiness", "ready for production", "release readiness", "deploy to production"],
        "pipeline_failure": ["pipeline failure", "failed pipeline", "ci failure", "build failure"],
        "new_service": ["new microservice", "create a service", "scaffold service", "new service"],
        "codebase_intelligence": ["understand this repository", "explain this codebase", "codebase", "repository architecture"],
        "infrastructure_change": ["terraform", "infrastructure change", "provision", "helm upgrade"],
    }
    selected = next((name for name, terms in patterns.items() if any(term in text for term in terms)), "general_engineering")
    return {"type": selected}

async def get_agents():
    async with httpx.AsyncClient(timeout=20) as client:
        r=await client.get(f"{AGENTHUB_API}/api/v1/agents");r.raise_for_status()
        return [a for a in r.json().get("agents",[]) if a.get("status")=="published"]

async def plan_node(state: State):
    agents=await get_agents()
    intent=state.get("intent", {"type":"general_engineering"})
    catalog=[{"id":a["id"],"name":a["name"],"description":a.get("description",""),"version":a.get("version",1)} for a in agents]
    llm=ChatOpenAI(model=OPENAI_MODEL,temperature=0)
    prompt=("Select up to 5 relevant agents from this catalog. Never invent IDs. "
      "Return JSON only: {\"steps\":[{\"agent_id\":\"...\",\"reason\":\"...\"}]}. "
      "Only select agents that can provide useful evidence for the task.\n"
      f"Workflow intent: {intent['type']}\nTask: {state['task']}\nCatalog: {json.dumps(catalog)}")
    response=await llm.ainvoke(prompt)
    content=response.content if isinstance(response.content,str) else str(response.content)
    try:
        parsed=json.loads(content[content.find("{"):content.rfind("}")+1])
        valid={a["id"] for a in agents}
        plan=[x for x in parsed.get("steps",[]) if x.get("agent_id") in valid][:5]
    except Exception: plan=[]
    return {"agents":agents,"plan":plan,"intent":intent}

async def approval_node(state: State):
    decision=interrupt({"type":"approval_required","message":"Review the proposed agent execution plan before running it.","task":state["task"],"plan":state.get("plan",[])})
    return {"approved":bool(decision.get("approved",False)),"approval_comment":decision.get("comment","")}

def route_after_approval(state: State):
    return "execute" if state.get("approved") else "rejected"

async def execute_one(client,agent,task,reason):
    try:
        version=int(agent.get("version",1))
        url=f"{AGENTHUB_API}/api/v1/agents/{agent['id']}/versions/{version}/execute"
        r=await client.post(url,json={"task":task,"text":task})
        try: payload=r.json()
        except Exception: payload={}
        return {"agent_id":agent["id"],"agent_name":agent["name"],"status":"completed" if r.is_success else "failed",
                "output":payload.get("output",payload.get("error",r.text[:2000])),"reason":reason}
    except Exception as exc:
        return {"agent_id":agent["id"],"agent_name":agent["name"],"status":"failed","error":str(exc),"reason":reason}

async def execute_node(state: State):
    by_id={a["id"]:a for a in state.get("agents",[])}
    selected=[(by_id[s["agent_id"]],s.get("reason","")) for s in state.get("plan",[]) if s["agent_id"] in by_id]
    async with httpx.AsyncClient(timeout=100) as client:
        results=await asyncio.gather(*(execute_one(client,a,state["task"],reason) for a,reason in selected))
    return {"results":results}

async def aggregate_node(state: State):
    if not state.get("approved"):
        return {"summary":"Execution was not approved. No agents were run."}
    llm=ChatOpenAI(model=OPENAI_MODEL,temperature=0)
    prompt=("Summarize these multi-agent results. Distinguish successes, failures and missing coverage. "
      "Never claim a check passed unless its output supports that.\n"
      f"Task: {state['task']}\nResults: {json.dumps(state.get('results',[]))}")
    response=await llm.ainvoke(prompt)
    return {"summary":response.content if isinstance(response.content,str) else str(response.content)}

def build_graph():
    g=StateGraph(State)
    g.add_node("plan",plan_node);g.add_node("approval",approval_node)
    g.add_node("execute",execute_node);g.add_node("aggregate",aggregate_node)
    g.add_node("rejected",lambda state: {"summary":"Execution was rejected by the approver. No agents were run."})
    g.set_entry_point("plan");g.add_edge("plan","approval")
    g.add_conditional_edges("approval",route_after_approval,{"execute":"execute","rejected":"rejected"})
    g.add_edge("execute","aggregate");g.add_edge("rejected",END);g.add_edge("aggregate",END)
    return g.compile(checkpointer=checkpointer)

@app.on_event("startup")
async def startup():
    global checkpointer,checkpointer_context,conductor
    database_url=os.getenv("CONDUCTOR_DATABASE_URL","").strip()
    if database_url:
        checkpointer_context=AsyncPostgresSaver.from_conn_string(database_url)
        checkpointer=await checkpointer_context.__aenter__()
        await checkpointer.setup()
        checkpoint_backend="postgres"
    else:
        checkpointer_context=AsyncSqliteSaver.from_conn_string(CHECKPOINT_PATH)
        checkpointer=await checkpointer_context.__aenter__()
        await checkpointer.setup()
        checkpoint_backend="sqlite"
    conductor=build_graph()
    app.state.checkpoint_backend=checkpoint_backend

def build_deep_agent():
    model_name = os.getenv('OPENAI_MODEL', 'gpt-4.1-mini').strip()
    return create_deep_agent(
        model=f'openai:{model_name}',
        system_prompt=('You are AgentHub Engineering Supervisor. Plan engineering work, delegate to specialists, and ground conclusions in supplied evidence. Never claim access to Jira, GitLab, Confluence, Datadog, Shipit or repositories unless a connected tool or supplied context provides evidence. This runtime is analysis and planning only; do not claim to create branches, merge requests, deploy or change infrastructure.'),
        subagents=[
            {'name':'jira-analyst','description':'Analyse Jira tickets, customer reports and acceptance criteria.','system_prompt':'Extract the problem, expected behaviour, acceptance criteria, risks and unanswered questions. Do not invent ticket facts.'},
            {'name':'repository-explorer','description':'Analyse repository structure and source excerpts supplied in context.','system_prompt':'Identify likely components, files, call paths and evidence. Never claim to have searched a repository unless its contents are supplied.'},
            {'name':'architecture-advisor','description':'Assess architecture, dependencies and change impact.','system_prompt':'Map known components and dependencies, distinguish evidence from assumptions, and highlight risks.'},
            {'name':'test-strategist','description':'Create test scenarios, edge cases and validation plans.','system_prompt':'Produce unit, integration and regression scenarios tied to acceptance criteria.'}
        ],
        skills=['/app/skills/engineering'],
        checkpointer=checkpointer,
        name='agenthub-engineering-supervisor'
    )

@app.on_event("shutdown")
async def shutdown():
    if checkpointer_context is not None:
        await checkpointer_context.__aexit__(None,None,None)

@app.get("/deep-agent/status")
async def deep_agent_status(authorization: str | None = Header(default=None)):
    auth(authorization)
    return {"available": True, "framework": "deepagents", "subagents": ["jira-analyst", "repository-explorer", "architecture-advisor", "test-strategist"], "skills": ["engineering"], "checkpoint": getattr(app.state, "checkpoint_backend", "unknown"), "execution_scope": "analysis_and_planning_only"}

@app.post("/deep-agent/run")
async def deep_agent_run(req: DeepAgentRunRequest, authorization: str | None = Header(default=None)):
    auth(authorization)
    global deep_agent_runtime
    if deep_agent_runtime is None:
        try:
            deep_agent_runtime = build_deep_agent()
        except Exception as exc:
            raise HTTPException(status_code=503, detail=f"Deep Agent runtime unavailable: {exc}")
    thread_id = str(uuid.uuid4())
    config = {"configurable": {"thread_id": thread_id}}
    prompt = req.task
    if req.context:
        prompt += "\\n\\nDeveloper context (supplied evidence, not independently verified):\\n" + json.dumps(req.context, ensure_ascii=False)
    try:
        result = await deep_agent_runtime.ainvoke({"messages": [{"role": "user", "content": prompt}]}, config=config)
        messages = result.get("messages", [])
        final_message = messages[-1] if messages else None
        answer = getattr(final_message, "content", str(final_message)) if final_message else "No response generated."
        if not isinstance(answer, str):
            answer = json.dumps(answer, ensure_ascii=False, default=str)
        trace = []
        for index, message in enumerate(messages):
            role = message.__class__.__name__
            item = {"step": index + 1, "message_type": role}
            name = getattr(message, "name", None)
            if name:
                item["name"] = name
            tool_calls = getattr(message, "tool_calls", None) or []
            if tool_calls:
                item["tool_calls"] = [{"name": call.get("name", "tool"), "args": call.get("args", {})} for call in tool_calls]
            content = getattr(message, "content", "")
            if isinstance(content, str) and content:
                item["content_preview"] = content[:1200]
            elif content:
                item["content_preview"] = str(content)[:1200]
            trace.append(item)
        return {"runtime": "deepagents", "thread_id": thread_id, "status": "completed", "answer": answer, "execution_trace": trace, "execution_scope": "analysis_and_planning_only"}
    except Exception as exc:
        raise HTTPException(status_code=502, detail=f"Deep Agent execution failed: {exc}")


@app.post("/deep-agent/stream")
async def deep_agent_stream(req: DeepAgentRunRequest, authorization: str | None = Header(default=None)):
    auth(authorization)
    global deep_agent_runtime
    if deep_agent_runtime is None:
        try:
            deep_agent_runtime = build_deep_agent()
        except Exception as exc:
            raise HTTPException(status_code=503, detail=f"Deep Agent runtime unavailable: {exc}")
    thread_id = str(uuid.uuid4())
    config = {"configurable": {"thread_id": thread_id}}
    prompt = req.task
    if req.context:
        prompt += "\\n\\nDeveloper context (supplied evidence, not independently verified):\\n" + json.dumps(req.context, ensure_ascii=False)

    async def events():
        yield "event: started\\ndata: " + json.dumps({"thread_id": thread_id, "runtime": "deepagents"}) + "\\n\\n"
        try:
            async for event in deep_agent_runtime.astream_events(
                {"messages": [{"role": "user", "content": prompt}]},
                config=config, version="v2"
            ):
                kind = event.get("event", "")
                data = {"event": kind, "name": event.get("name", ""),
                        "run_id": str(event.get("run_id", "")),
                        "parent_ids": [str(x) for x in event.get("parent_ids", [])]}
                if kind.endswith("_start"):
                    payload = event.get("data", {}).get("input", {})
                    if isinstance(payload, dict):
                        messages = payload.get("messages", [])
                        if messages:
                            data["input_preview"] = str(messages[-1])[:500]
                elif kind.endswith("_end"):
                    output = event.get("data", {}).get("output", {})
                    if isinstance(output, dict):
                        messages = output.get("messages", [])
                        if messages:
                            last = messages[-1]
                            data["output_preview"] = str(getattr(last, "content", last))[:700]
                    elif output is not None:
                        data["output_preview"] = str(output)[:700]
                if kind in ("on_chain_start", "on_chain_end", "on_tool_start", "on_tool_end",
                            "on_chat_model_start", "on_chat_model_end", "on_chain_error", "on_tool_error"):
                    yield "event: runtime\\ndata: " + json.dumps(data, ensure_ascii=False, default=str) + "\\n\\n"
            snapshot = await deep_agent_runtime.aget_state(config)
            messages = snapshot.values.get("messages", [])
            last = messages[-1] if messages else None
            answer = getattr(last, "content", str(last)) if last else "No response generated."
            if not isinstance(answer, str):
                answer = json.dumps(answer, ensure_ascii=False, default=str)
            yield "event: completed\\ndata: " + json.dumps({"thread_id": thread_id, "status": "completed",
                "answer": answer, "execution_scope": "analysis_and_planning_only"}, ensure_ascii=False) + "\\n\\n"
        except Exception as exc:
            yield "event: error\\ndata: " + json.dumps({"thread_id": thread_id, "error": str(exc)}) + "\\n\\n"

    return StreamingResponse(events(), media_type="text/event-stream",
        headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"})


@app.post("/deep-agent/continue")
async def deep_agent_continue(req: dict[str, Any], authorization: str | None = Header(default=None)):
    auth(authorization)
    global deep_agent_runtime
    thread_id = str(req.get("thread_id", "")).strip()
    task = str(req.get("task", "")).strip()
    if not thread_id or len(task) < 5:
        raise HTTPException(status_code=400, detail="thread_id and a task of at least 5 characters are required")
    if deep_agent_runtime is None:
        try:
            deep_agent_runtime = build_deep_agent()
        except Exception as exc:
            raise HTTPException(status_code=503, detail=f"Deep Agent runtime unavailable: {exc}")
    config = {"configurable": {"thread_id": thread_id}}
    try:
        result = await deep_agent_runtime.ainvoke(
            {"messages": [{"role": "user", "content": task}]}, config=config
        )
        messages = result.get("messages", [])
        last = messages[-1] if messages else None
        answer = getattr(last, "content", str(last)) if last else "No response generated."
        if not isinstance(answer, str):
            answer = json.dumps(answer, ensure_ascii=False, default=str)
        return {"runtime": "deepagents", "thread_id": thread_id, "status": "continued",
                "answer": answer, "execution_scope": "analysis_and_planning_only"}
    except Exception as exc:
        raise HTTPException(status_code=502, detail=f"Could not continue Deep Agent thread: {exc}")

@app.get("/auth-check")
async def auth_check(authorization: str | None = Header(default=None)):
    auth(authorization)
    return {"authenticated": True}

@app.get("/openai-check")
async def openai_check(authorization: str | None = Header(default=None)):
    auth(authorization)
    key=os.getenv("OPENAI_API_KEY","").strip()
    if not key:
        return {"configured":False,"reachable":False,"message":"OPENAI_API_KEY is missing."}
    try:
        async with httpx.AsyncClient(timeout=12) as client:
            response=await client.get("https://api.openai.com/v1/models",headers={"Authorization":f"Bearer {key}"})
        if response.status_code==200:
            return {"configured":True,"reachable":True,"message":"OpenAI accepted the configured API key."}
        if response.status_code==401:
            return {"configured":True,"reachable":False,"message":"OpenAI rejected the API key (401). Check the key in Render."}
        return {"configured":True,"reachable":False,"message":f"OpenAI returned HTTP {response.status_code}."}
    except Exception:
        return {"configured":True,"reachable":False,"message":"Could not reach the OpenAI API from the conductor service."}

@app.get("/healthz")
async def health():
    return {"status":"ok","runtime":"langgraph","checkpoint":getattr(app.state,"checkpoint_backend","unknown"),"parallel_agent_execution":True,"approval_gate":True}

@app.post("/run")
async def run(req:RunRequest,authorization:str|None=Header(default=None)):
    auth(authorization)
    thread_id=str(uuid.uuid4())
    config={"configurable":{"thread_id":thread_id}}
    try:
        intent=classify_intent(req.task)
        context=req.context
        result=await conductor.ainvoke({"task":req.task,"mode":req.mode,"intent":intent,"context":context,"results":[]},config=config)
        pending=result.get("__interrupt__",[])
        if pending:
            value=pending[0].value if hasattr(pending[0],"value") else {}
            return {"runtime":"langgraph","thread_id":thread_id,"status":"awaiting_approval","intent":intent,"mode":req.mode,"plan":value.get("plan",[]),"approval":value}
        return {"runtime":"langgraph","thread_id":thread_id,"status":"completed","intent":intent,"mode":req.mode,"plan":result.get("plan",[]),"results":result.get("results",[]),"summary":result.get("summary","")}
    except Exception as exc:
        raise HTTPException(status_code=502,detail=f"conductor execution failed: {exc}")

@app.post("/resume")
async def resume(req:ResumeRequest,authorization:str|None=Header(default=None)):
    auth(authorization)
    config={"configurable":{"thread_id":req.thread_id}}
    try:
        result=await conductor.ainvoke(Command(resume={"approved":req.approved,"comment":req.comment}),config=config)
        return {"runtime":"langgraph","thread_id":req.thread_id,"status":"completed" if req.approved else "rejected",
                "plan":result.get("plan",[]),"results":result.get("results",[]),"summary":result.get("summary","")}
    except Exception as exc:
        raise HTTPException(status_code=502,detail=f"could not resume conductor: {exc}")

@app.get("/runs/{thread_id}")
async def get_run(thread_id:str,authorization:str|None=Header(default=None)):
    auth(authorization)
    config={"configurable":{"thread_id":thread_id}}
    try:
        snapshot=await conductor.aget_state(config)
        interrupts=[]
        for task in snapshot.tasks:
            for item in task.interrupts:
                interrupts.append(item.value)
        return {"thread_id":thread_id,"values":snapshot.values,"next":list(snapshot.next),"interrupts":interrupts}
    except Exception as exc:
        raise HTTPException(status_code=404,detail=f"run not found: {exc}")

@app.post("/stream")
async def stream(req:RunRequest,authorization:str|None=Header(default=None)):
    auth(authorization)
    async def events():
        thread_id=str(uuid.uuid4());config={"configurable":{"thread_id":thread_id}}
        yield "event: started\ndata: "+json.dumps({"thread_id":thread_id})+"\n\n"
        try:
            async for chunk in conductor.astream({"task":req.task,"results":[]},config=config,stream_mode="updates"):
                yield "event: update\ndata: "+json.dumps(chunk,default=str)+"\n\n"
            snap=await conductor.aget_state(config)
            interrupts=snap.tasks[0].interrupts if snap.tasks else []
            if interrupts:
                val=interrupts[0].value
                yield "event: approval_required\ndata: "+json.dumps({"thread_id":thread_id,"approval":val})+"\n\n"
            else:
                yield "event: completed\ndata: "+json.dumps({"thread_id":thread_id,"state":snap.values},default=str)+"\n\n"
        except Exception as exc:
            yield "event: error\ndata: "+json.dumps({"error":str(exc)})+"\n\n"
    return StreamingResponse(events(),media_type="text/event-stream")
