@import io.flowcatalyst.framework.ui.kit.*
@import static io.flowcatalyst.framework.ui.kit.Markup.*
@param Props.Calendar.Day d
<span aria-hidden="true">${d.day()}</span><span class="fc-sr-only">${d.name()}</span>@if(d.marked())<span class="fc-calendar-mark" aria-hidden="true"></span>@endif
