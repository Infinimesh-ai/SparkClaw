// Handler userscript entry: registers every mail operation with GM.mcp.
import {register} from './common.mjs';
import {readHandlers} from './read.mjs';
import {sendHandlers, pruneSendMarkers} from './send/index.mjs';

pruneSendMarkers();
register({...readHandlers(), ...sendHandlers()}).catch(error => console.error('SparkClaw mail handlers', error));
