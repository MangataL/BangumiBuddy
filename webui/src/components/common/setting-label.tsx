import { Info } from "lucide-react";
import { Label } from "@/components/ui/label";
import { Button } from "@/components/ui/button";
import { TooltipProvider } from "@/components/ui/tooltip";
import {
  HybridTooltip,
  HybridTooltipContent,
  HybridTooltipTrigger,
} from "@/components/common/tooltip";

export interface SettingLabelProps {
  htmlFor: string;
  label: string;
  description: string;
}

export function SettingLabel({ htmlFor, label, description }: SettingLabelProps) {
  return (
    <div className="flex items-center gap-1.5 sm:w-48 shrink-0">
      <Label htmlFor={htmlFor} className="text-sm font-medium">
        {label}
      </Label>
      <TooltipProvider>
        <HybridTooltip>
          <HybridTooltipTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="h-5 w-5 shrink-0 rounded-full"
              aria-label={`${label}说明`}
            >
              <Info className="h-3.5 w-3.5 text-muted-foreground" />
            </Button>
          </HybridTooltipTrigger>
          <HybridTooltipContent className="max-w-xs">
            <p>{description}</p>
          </HybridTooltipContent>
        </HybridTooltip>
      </TooltipProvider>
    </div>
  );
}
