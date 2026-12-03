// The visual and accessibility fixtures (B022): which screens, in which state, theme and size. A case's name is the
// file name of its baseline; "shot" adds a second screenshot (<name>@region) scrolled to the part the screen is about. "steps" run after the screen settles: a key press or a click by visible text.

const desk={width:1280,height:800,scale:1};
// 200%: a 1280 × 800 window with text and layout zoomed twice is a 640 × 400 CSS-pixel page at 2 device pixels each.
const zoom={width:640,height:400,scale:2};

const flow=(hash,expectVisible,...buttons)=>({hash,expectVisible,steps:buttons.map(click=>({click}))});
const SECONDARY={
 'project-create':flow('#/projects','form[aria-label="New project"]','NEW PROJECT…'),
 'project-overview':flow('#/projects/fixture-project','ul[aria-label="Issues by status"] li:nth-child(7)'),
 'project-issues':flow('#/projects/fixture-project/issues','.project-issues .issue-list .row'),
 'project-add-existing':flow('#/projects/fixture-project/issues','section[aria-label="Add existing issues"]','ADD EXISTING ISSUES…'),
 'project-backlog':flow('#/projects/fixture-project/backlog','.project-backlog .backlog-toolbar'),
 'project-insights':flow('#/projects/fixture-project/insights','.project-insights .analytics'),
 'sprint-capacity':flow('#/sprints','details[open] input[type=number]','PLAN A SPRINT…','Optional capacity'),
 'agent-create':flow('#/teammates','details[open] input[type=number]','+ NEW AGENT','Execution defaults'),
 'template-create':flow('#/templates','details[open] textarea','ADD A TEMPLATE…','Acceptance, context & validation'),
 'rule-create':flow('#/fields','details[open] .type-chips','Readiness rules','ADD A RULE…','When it applies'),
 'budget-create':flow('#/usage','.work-form[aria-label="Add a budget"]','Budgets','ADD A BUDGET…'),
 'rate-create':flow('#/usage','.work-form[aria-label="Add a rate"]','Rates','STATE A RATE…'),
 'rate-card':flow('#/usage','.settings-panel table','Rates','SHOW THE RATE CARD'),
 'collector-remove':flow('#/connections','.collector-grid .raised.danger','Collection details','REMOVE…'),
 't3-permissions':flow('#/connections','details[open] .props','T3 Code','Access and permissions'),
 'credential-create':flow('#/connections','.work-form[aria-label="Add a credential"]','Credentials','ADD A CREDENTIAL…'),
 'issue-formatting':flow('#/issues','.issue-composer .md-tools','+ NEW ISSUE','Formatting'),
 'field-edit':flow('#/fields','.choice-editor','EDIT…'),
 'field-archive':flow('#/fields','.raised.danger','ARCHIVE…'),
 'updates-available':flow('#/settings/updates','.release-notes','CHECK NOW'),
};

const SCREENS={
 'issues-list':{hash:'#/issues',shot:'.filters'},
 settings:flow('#/issues','.settings-groups','Settings'),
 ...SECONDARY,
 'issue-filters':{hash:'#/issues',steps:[{click:'Filters'}],shot:'.filter-panel',expectVisible:'.filter-panel'},
 'field-create':{hash:'#/fields',steps:[{click:'ADD A FIELD…'}],shot:'.field-composer',expectVisible:'.field-composer'},
 'inbox-settings':{hash:'#/settings/notifications',shot:'.preference-grid'},
 'issues-board':{hash:'#/issues',view:'board',shot:'.board'},
 'issue-detail':{hash:'#/issues/fixture-1',shot:'section[aria-label^="Issue "]'},
 'issue-new':{hash:'#/issues',steps:[{click:'+ NEW ISSUE'}],shot:'section[aria-label="New issue"]',expectVisible:'section[aria-label="New issue"]'},
 inbox:{hash:'#/inbox'},
 projects:{hash:'#/projects'},
 sprints:{hash:'#/sprints'},
 reviews:{hash:'#/reviews'},
 'review-detail':{hash:'#/reviews/fixture-sub-0',shot:'section[aria-label^="Review "]'},
 teammates:{hash:'#/teammates'},
 'teammate-detail':{hash:'#/teammates/fixture-atlas'},
 'issue-runs':{hash:'#/issues/fixture-4',shot:'.attempts'},
 'issue-comments':{hash:'#/issues/fixture-1',shot:'.comments'},
 'issue-reopen':{hash:'#/issues/fixture-6',steps:[{click:'REOPEN…'}],expectVisible:'.reopen-form',shot:'.reopen-form'},
 'credential-issued':{hash:'#/teammates/fixture-atlas',steps:[{click:'ISSUE A CREDENTIAL…'},{type:'Codex on this Mac'},{click:'ISSUE'}],expectVisible:'[aria-label="MCP configuration"]',shot:'.issued-secret'},
 usage:{hash:'#/usage'},
 connections:{hash:'#/connections'},
 fields:{hash:'#/fields'},
 templates:{hash:'#/templates'},
 analytics:{hash:'#/analytics'},
 workspaces:{hash:'#/workspaces'},
 appearance:{hash:'#/appearance'},
 import:{hash:'#/import'},
 backlog:{hash:'#/backlog'},
 'backlog-preview':{hash:'#/backlog/fixture-2',shot:'.backlog-preview'},
 'backlog-bulk':{hash:'#/backlog',steps:[{click:'Drafts, 3 waiting'},{click:'Select TI-1'},{click:'Select TI-2'}],expectVisible:'[role=toolbar][aria-label="Bulk actions"]',shot:'.bulkbar'},
 'backlog-split':{hash:'#/backlog/fixture-2',steps:[{click:'SPLIT…'},{type:'Map labels\nMap users\nHandle rate limits'}],expectVisible:'textarea',shot:'.backlog-preview'},
 'not-found':{hash:'#/settings/old'},
 palette:{hash:'#/issues',steps:[{key:'k',meta:true}],expectVisible:'[role=dialog][aria-label="Command palette"]'},
 capture:{hash:'#/issues',steps:[{key:'k',meta:true},{type:'capture'},{key:'Enter'}],expectVisible:'[role=dialog][aria-label="Capture an issue"]'},
 shortcuts:{hash:'#/issues',steps:[{key:'?',shift:true}],expectVisible:'[role=dialog][aria-label="Keyboard shortcuts"]'},
};

const make=(screen,scenario,theme,size)=>{
 const c={name:`${scenario}-${theme}-${size===zoom?'200':'100'}-${screen}`,screen,scenario,theme,...size,...SCREENS[screen]};
 if(scenario==='long'&&screen==='issue-detail')c.hash='#/issues/v-1'; // an issue with a long title and description
 return c;
};

export const CASES=[
 // Every screen as shipped: the default look, which is compared with the approved baseline.
 ...Object.keys(SCREENS).map(s=>make(s,'sample','notebook',desk)),
 // A dark community theme over the busiest screens: invariants and contrast, not equality with Notebook.
 ...['issues-list','issues-board','issue-detail','issue-new','inbox','review-detail','usage','analytics','appearance','palette','backlog-preview','backlog-bulk','issue-comments','issue-runs'].map(s=>make(s,'sample','midnight',desk)),
 // 200% text and layout.
 ...Object.keys(SECONDARY).map(s=>make(s,'sample','notebook',zoom)),
 ...['backlog','backlog-preview','backlog-bulk','backlog-split','credential-issued','issue-reopen','issue-comments','issue-runs','projects','settings','issue-filters','field-create','inbox-settings','issues-list','issues-board','issue-detail','issue-new','inbox','review-detail','teammate-detail','usage','analytics','appearance','palette','capture'].map(s=>make(s,'sample','notebook',zoom)),
 // States around the data.
 ...['issues-list','backlog','inbox','projects','sprints','reviews','teammates','usage','analytics','templates'].map(s=>make(s,'empty','notebook',desk)),
 ...['issues-list','issue-detail','inbox','reviews','analytics','usage'].map(s=>make(s,'error','notebook',desk)),
 ...['issues-list','inbox'].map(s=>make(s,'offline','notebook',desk)),
 make('issues-list','firstrun','notebook',desk),make('issues-list','firstrun','notebook',zoom),
 ...['issues-list','issue-detail','reviews','backlog-preview'].map(s=>make(s,'agent','notebook',desk)),
 ...['issues-list','issues-board','backlog'].map(s=>make(s,'dense','notebook',desk)),make('issues-list','dense','notebook',zoom),
 ...['issues-list','issues-board','issue-detail','teammates'].map(s=>make(s,'long','notebook',desk)),make('issue-detail','long','notebook',zoom),
];
