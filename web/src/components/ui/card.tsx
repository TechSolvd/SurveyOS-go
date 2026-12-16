import type { ComponentProps } from "react";

// Source-owned shadcn/ui card, with SurveyOS styles defined in style.css.
export function Card(props: ComponentProps<"div">) {
  return <div data-slot="card" className="record" {...props} />;
}

export function CardHeader(props: ComponentProps<"div">) {
  return <div data-slot="card-header" className="line" {...props} />;
}

export function CardTitle(props: ComponentProps<"h3">) {
  return <h3 data-slot="card-title" {...props} />;
}

export function CardContent(props: ComponentProps<"div">) {
  return <div data-slot="card-content" {...props} />;
}
